package main

import (
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"vocabulary_trainer/db"
	"vocabulary_trainer/email"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/llm"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed frontend
var frontendFS embed.FS

type PageData struct {
	Title       string
	ActiveNav   string
	ExtraHead   template.HTML
	PageScripts []string
	IsAdmin     bool
}

var templateCache map[string]*template.Template

func initTemplates(fsys fs.FS) {
	templateCache = make(map[string]*template.Template)
	pages := []string{"train", "vocab", "stats", "mnemonics", "mismatches", "pinyin", "texts", "settings", "admin-dashboard"}
	for _, name := range pages {
		t, err := template.ParseFS(fsys, "layout.html", name+".html")
		if err != nil {
			log.Fatalf("template parse error for %s: %v", name, err)
		}
		templateCache[name] = t
	}
	initImpressumTemplate(fsys)
}

func renderTemplate(w http.ResponseWriter, name string, data PageData) {
	t, ok := templateCache[name]
	if !ok {
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("template execute error %s: %v", name, err)
	}
}

func checkIsAdmin(r *http.Request, store *db.Store) bool {
	role, err := store.GetUserRole(r.Context(), handlers.UserIDFromContext(r.Context()))
	return err == nil && role == "admin"
}

func main() {
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "data/vocab.db"
	}

	if dir := filepath.Dir(dbPath); dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			log.Fatalf("Failed to create data directory %s: %v", dir, err)
		}
	}

	store, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}
	defer store.Close()

	// First start with library references (ADR-0005): fill the shared
	// library's glosses from the dictionaries once. Later dictionary updates
	// go through cmd/refresh-library.
	if need, err := store.LibraryNeedsPrefill(context.Background()); err != nil {
		log.Fatalf("Failed to check library: %v", err)
	} else if need {
		log.Printf("Library: filling glosses from the dictionaries (one-time)…")
		report, err := store.RefreshLibrary(context.Background())
		if err != nil {
			log.Fatalf("Failed to fill library: %v", err)
		}
		log.Printf("Library: %d words, %d glosses added, %d without dictionary entry", report.Words, report.Added, report.Missing)
	}
	// One-time conversion of copied list imports to library references. A
	// backup of the database is written next to it first; a failed check
	// rolls the conversion back and stops the server.
	if pending, err := store.LibraryConversionPending(context.Background()); err != nil {
		log.Fatalf("Failed to check library conversion: %v", err)
	} else if pending {
		backup := dbPath + ".pre-library-refs"
		log.Printf("Library conversion: writing backup %s…", backup)
		if err := store.BackupTo(context.Background(), backup); err != nil {
			log.Fatalf("Library conversion: backup failed, nothing converted: %v", err)
		}
		report, err := store.ConvertToLibraryReferences(context.Background())
		if err != nil {
			log.Fatalf("Library conversion failed and was rolled back (backup: %s): %v", backup, err)
		}
		log.Printf("Library conversion: %d users (%d kept exactly), %d words, %d copied glosses removed",
			report.Users, report.FaithfulUsers, report.Words, report.GlossWordsDeleted)
	}

	// TTS audio handler — always enabled.
	// AUDIO_DIR defaults to a sibling of the DB file.
	audioDir := os.Getenv("AUDIO_DIR")
	if audioDir == "" {
		audioDir = filepath.Join(filepath.Dir(dbPath), "audio")
	}
	audioH := &handlers.AudioHandler{
		Store:    store,
		AudioDir: audioDir,
	}
	log.Printf("TTS enabled: audio=%s", audioDir)
	// On an error, the app makes the missing audio again on the first play.
	if err := audioH.ConvertOldFiles(context.Background()); err != nil {
		log.Printf("Convert audio files of older versions: %v", err)
	}

	emailSender := email.NewSenderFromEnv()
	if emailSender != nil {
		log.Printf("Email enabled: SMTP configured")
	} else {
		log.Printf("Email disabled: SMTP not configured (new accounts auto-verified and logged in)")
	}

	appURL := os.Getenv("APP_URL")
	if appURL == "" {
		port0 := os.Getenv("PORT")
		if port0 == "" {
			port0 = "8080"
		}
		appURL = "http://localhost:" + port0
	}
	log.Printf("App URL: %s", appURL)

	sessionSecret := os.Getenv("SESSION_SECRET")
	appEnv := os.Getenv("APP_ENV")
	if err := handlers.RequireProductionSecret(sessionSecret, appEnv); err != nil {
		log.Fatalf("Refusing to start: %v", err)
	}
	if strings.EqualFold(appEnv, "dev") {
		log.Printf("APP_ENV=dev — relaxed startup checks enabled")
	}
	authH, err := handlers.NewAuthHandlerWithEnv(store, emailSender, appURL, sessionSecret, appEnv)
	if err != nil {
		log.Fatalf("Failed to initialise auth: %v", err)
	}
	// Leaked-password check (HIBP) on registration and password change.
	// HIBP_API_URL=off turns it off, for example on a server without
	// internet access.
	hibpURL := os.Getenv("HIBP_API_URL")
	if hibpURL == "" {
		hibpURL = handlers.DefaultPwnedPasswordsURL
	}
	if strings.EqualFold(hibpURL, "off") {
		log.Printf("Leaked-password check disabled (HIBP_API_URL=off)")
	} else {
		authH.PwnedPasswordsURL = hibpURL
		log.Printf("Leaked-password check enabled: %s", hibpURL)
	}

	settingsH := handlers.NewSettingsHandler(store, authH.Secret())
	llmAllowedHosts, err := llm.ParseAllowedHosts(os.Getenv("LLM_ALLOWED_HOSTS"))
	if err != nil {
		log.Fatalf("LLM_ALLOWED_HOSTS: %v", err)
	}
	settingsH.LLMAllowedHosts = llmAllowedHosts
	if v := os.Getenv("LLM_USER_LOCAL_ENABLED"); v != "" {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			log.Fatalf("LLM_USER_LOCAL_ENABLED: want true or false, got %q", v)
		}
		settingsH.UserLocalLLM = enabled
	}
	if !settingsH.UserLocalLLM {
		log.Printf("Local LLM provider for users: off (set LLM_USER_LOCAL_ENABLED=true to let users set their own LLM URL)")
	} else if len(llmAllowedHosts) == 0 {
		log.Printf("Local LLM provider for users: on, public URLs only (set LLM_ALLOWED_HOSTS to allow LAN servers)")
	} else {
		log.Printf("Local LLM provider for users: on, public URLs and LLM_ALLOWED_HOSTS=%s", os.Getenv("LLM_ALLOWED_HOSTS"))
	}

	translateH := &handlers.TranslateHandler{Store: store, SettingsHandler: settingsH}
	if key := os.Getenv("DEEPL_API_KEY"); key != "" {
		lang := os.Getenv("DEEPL_TARGET_LANGUAGE")
		if lang == "" {
			lang = "EN"
		}
		translateH.APIKey = key
		translateH.TargetLang = strings.ToUpper(lang)
		log.Printf("DeepL translation enabled: target=%s", strings.ToUpper(lang))
	}
	if base := os.Getenv("DEEPL_API_BASE_URL"); base != "" {
		translateH.BaseURL = base
		log.Printf("DeepL API base URL overridden: %s", base)
	}

	maxNewWords := 5
	if v := os.Getenv("MAX_NEW_WORDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			maxNewWords = n
		}
	}
	log.Printf("Daily new-word default: %d (set MAX_NEW_WORDS to change; users can override in settings)", maxNewWords)
	store.DefaultMaxNewWords = maxNewWords

	pinyinAudioDir := os.Getenv("PINYIN_AUDIO_DIR")

	pinyinAudioDirs := []string{}
	if extra := os.Getenv("PINYIN_AUDIO_DIRS"); extra != "" {
		for _, d := range strings.Split(extra, ":") {
			if d = strings.TrimSpace(d); d != "" {
				pinyinAudioDirs = append(pinyinAudioDirs, d)
			}
		}
	} else if pinyinAudioDir == "" {
		pinyinAudioDirs = append(pinyinAudioDirs, filepath.Join(filepath.Dir(dbPath), "pinyin-audio"))
	} else {
		pinyinAudioDirs = append(pinyinAudioDirs, pinyinAudioDir)
	}
	log.Printf("Pinyin audio dirs: %v", pinyinAudioDirs)

	wordsH := &handlers.WordsHandler{Store: store, Audio: audioH}
	csvMaxMB := envInt("CSV_MAX_UPLOAD_MB", 8)
	csvMaxRows := envInt("CSV_MAX_ROWS", 5000)
	log.Printf("CSV upload limits: max=%dMB rows=%d (set CSV_MAX_UPLOAD_MB / CSV_MAX_ROWS to change)", csvMaxMB, csvMaxRows)
	uploadCSVH := &handlers.UploadCSVHandler{
		Store:    store,
		Audio:    audioH,
		MaxBytes: int64(csvMaxMB) << 20,
		MaxRows:  csvMaxRows,
	}
	ankiMaxMB := envInt("ANKI_MAX_UPLOAD_MB", 50)
	log.Printf("Anki upload limit: max=%dMB notes=%d (set ANKI_MAX_UPLOAD_MB / CSV_MAX_ROWS to change)", ankiMaxMB, csvMaxRows)
	ankiH := &handlers.AnkiHandler{
		Store:    store,
		Audio:    audioH,
		MaxBytes: int64(ankiMaxMB) << 20,
		MaxRows:  csvMaxRows,
	}
	importWorker := handlers.NewImportWorker(store)
	importH := &handlers.ImportHandler{Store: store, Worker: importWorker}
	tagsH := &handlers.TagsHandler{Store: store}
	demoH := &handlers.DemoHandler{Store: store}
	quizH := &handlers.QuizHandler{Store: store}
	mismatchH := &handlers.MismatchesHandler{Store: store}
	hanziH := &handlers.HanziHandler{Store: store}
	hmmH := &handlers.HMMHandler{Store: store, Translate: translateH}
	hmmQuizH := &handlers.HMMQuizHandler{Store: store}
	pinyinQuizH := &handlers.PinyinQuizHandler{Store: store, PinyinAudioDirs: pinyinAudioDirs}
	componentH := &handlers.ComponentHandler{Store: store}
	adminH := &handlers.AdminHandler{Store: store}

	llmClient := llm.NewClientFromEnv()
	var llmH *handlers.LLMHandler
	if llmClient != nil {
		llmH = &handlers.LLMHandler{Client: llmClient, Store: store, SettingsHandler: settingsH}
		log.Printf("LLM enabled: provider=%s", llmClient.Name())
	} else {
		llmH = &handlers.LLMHandler{Store: store, SettingsHandler: settingsH}
	}

	// Reading texts: generated by the LLM in the background, sentence audio
	// made by a throttled TTS queue. TEXT_DAILY_LIMIT caps the texts a user
	// creates per day (0 = no limit).
	textDailyLimit := 20
	if v := os.Getenv("TEXT_DAILY_LIMIT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			log.Fatalf("TEXT_DAILY_LIMIT: want a number >= 0, got %q", v)
		}
		textDailyLimit = n
	}
	log.Printf("Reading texts: daily limit per user %d (set TEXT_DAILY_LIMIT to change, 0 = no limit)", textDailyLimit)
	textWorker := handlers.NewTextWorker(store, llmClient, audioDir)
	textsH := &handlers.TextsHandler{Store: store, LLM: llmH, Worker: textWorker, DailyLimit: textDailyLimit}

	// In-app GitHub issue reporting (optional). Enabled when both GITHUB_TOKEN
	// and GITHUB_ISSUE_REPO are set; otherwise the route returns 503 and the
	// frontend hides the report button.
	githubH := &handlers.GitHubHandler{Store: store, APIBaseURL: os.Getenv("GITHUB_API_BASE_URL")}
	if tok := os.Getenv("GITHUB_TOKEN"); tok != "" {
		if repo := os.Getenv("GITHUB_ISSUE_REPO"); repo != "" {
			githubH.Token = tok
			githubH.Repo = repo
			githubH.AssetsBranch = os.Getenv("GITHUB_ASSETS_BRANCH")
			labels := "from-app"
			if v := os.Getenv("GITHUB_ISSUE_LABELS"); v != "" {
				labels = v
			}
			for _, l := range strings.Split(labels, ",") {
				if l = strings.TrimSpace(l); l != "" {
					githubH.Labels = append(githubH.Labels, l)
				}
			}
			log.Printf("GitHub issue reporting enabled: repo=%s labels=%v", repo, githubH.Labels)
		} else {
			log.Printf("GitHub issue reporting disabled: GITHUB_TOKEN set but GITHUB_ISSUE_REPO missing")
		}
	}

	// Rate limiters. Defaults: unauth = 10 req/min per IP (brute-force budget
	// for login/register/verify-email); auth = 300 req/min per user (≈ 5 rps).
	authPerMin := envInt("RATE_LIMIT_AUTH_PER_MIN", 10)
	userPerMin := envInt("RATE_LIMIT_USER_PER_MIN", 300)
	expensivePerMin := envInt("RATE_LIMIT_EXPENSIVE_PER_MIN", 20)
	log.Printf("Rate limits per minute: unauth=%d auth-user=%d expensive=%d", authPerMin, userPerMin, expensivePerMin)
	userLimiter := handlers.NewRateLimiter(userPerMin, time.Minute)

	// Issue reporting is tightly limited per user AND per IP to deter spam.
	githubIssuePerMin := envInt("RATE_LIMIT_GITHUB_ISSUE_PER_MIN", 5)
	log.Printf("Rate limit per minute: github-issues=%d (per user and per IP)", githubIssuePerMin)

	r := chi.NewRouter()
	r.MethodNotAllowed(methodNotAllowed(r))
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(handlers.SecurityHeaders)
	r.Use(authH.Middleware)
	r.Use(handlers.UsageTracking(store))
	// Apply the user-bucket limiter to every request that survived auth
	// middleware (UserOrIPKey falls back to IP for unauth-allowed paths).
	r.Use(handlers.RateLimitMiddleware(userLimiter, handlers.UserOrIPKey()))

	// API routes, see handlers/routes.go.
	maxBodyBytes := int64(envInt("MAX_BODY_BYTES", 1<<20))
	log.Printf("Max request body: %d bytes (set MAX_BODY_BYTES to change)", maxBodyBytes)
	githubMaxBytes := int64(envInt("GITHUB_ISSUE_MAX_BODY_MB", 6)) << 20
	log.Printf("Max issue-report body: %d bytes (set GITHUB_ISSUE_MAX_BODY_MB to change)", githubMaxBytes)
	handlers.API{
		Auth:       authH,
		Demo:       demoH,
		Quiz:       quizH,
		Words:      wordsH,
		UploadCSV:  uploadCSVH,
		Anki:       ankiH,
		Import:     importH,
		Tags:       tagsH,
		LLM:        llmH,
		Texts:      textsH,
		Audio:      audioH,
		Mismatches: mismatchH,
		Hanzi:      hanziH,
		Translate:  translateH,
		HMM:        hmmH,
		HMMQuiz:    hmmQuizH,
		PinyinQuiz: pinyinQuizH,
		Components: componentH,
		Settings:   settingsH,
		GitHub:     githubH,
		Admin:      adminH,

		AuthPerMin:      authPerMin,
		ExpensivePerMin: expensivePerMin,
		IssuesPerMin:    githubIssuePerMin,

		MaxBodyBytes:  maxBodyBytes,
		IssueMaxBytes: githubMaxBytes,
		AnkiMaxBytes:  int64(ankiMaxMB) << 20,
	}.Register(r)

	// Static frontend files
	sub, err := fs.Sub(frontendFS, "frontend")
	if err != nil {
		log.Fatalf("Failed to create sub FS: %v", err)
	}

	initTemplates(sub)
	fileServer := http.FileServer(http.FS(noDirListingFS{sub}))

	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		serveFileFromFS(w, r, sub, "index.html")
	})
	r.Get("/vocab", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "vocab", PageData{
			Title:     "Vocabulary — Vocab Trainer",
			ActiveNav: "vocab",
			PageScripts: []string{
				"hmm-builder.js",
				"vocab-list.js",
				"vocab-form.js",
				"vocab-tags.js",
				"vocab-sentences.js",
				"import-lists.js",
				"vocab-import.js",
				"csv-upload.js",
				"anki-import.js",
				"vocab-download.js",
				"vocab-components.js",
			},
			IsAdmin: checkIsAdmin(r, store),
		})
	})
	r.Get("/mismatches", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "mismatches", PageData{
			Title:       "Mismatches — Vocab Trainer",
			ActiveNav:   "mismatches",
			PageScripts: []string{"mismatches.js"},
			IsAdmin:     checkIsAdmin(r, store),
		})
	})
	r.Get("/stats", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "stats", PageData{
			Title:       "Stats — Vocab Trainer",
			ActiveNav:   "stats",
			ExtraHead:   template.HTML(`<script src="chart.js"></script>`),
			PageScripts: []string{"stats.js"},
			IsAdmin:     checkIsAdmin(r, store),
		})
	})
	r.Get("/mnemonics", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "mnemonics", PageData{
			Title:       "Mnemonics — Vocab Trainer",
			ActiveNav:   "mnemonics",
			PageScripts: []string{"mnemonics.js"},
			IsAdmin:     checkIsAdmin(r, store),
		})
	})
	r.Get("/train", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "train", PageData{
			Title:     "Train — Vocab Trainer",
			ActiveNav: "train",
			PageScripts: []string{
				"hmm-builder.js",
				"train-answer.js",
				"train-audio.js",
				"import-lists.js",
				"csv-upload.js",
				"anki-import.js",
				"onboarding-wizard.js",
				"train-settings.js",
				"train-stats.js",
				"train-result.js",
				"train-matchgame.js",
				"train-card.js",
			},
			IsAdmin: checkIsAdmin(r, store),
		})
	})
	r.Get("/settings", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "settings", PageData{
			Title:       "Settings — Vocab Trainer",
			ActiveNav:   "settings",
			PageScripts: []string{"settings.js"},
			IsAdmin:     checkIsAdmin(r, store),
		})
	})
	r.Get("/login", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusMovedPermanently)
	})
	r.Get("/impressum", impressumHandler)
	r.Get("/credits", func(w http.ResponseWriter, r *http.Request) {
		serveFileFromFS(w, r, sub, "credits.html")
	})
	r.With(handlers.RequireAdmin(store)).Get("/admin-dashboard", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "admin-dashboard", PageData{
			Title:       "Admin Dashboard — Vocab Trainer",
			ActiveNav:   "admin-dashboard",
			ExtraHead:   template.HTML(`<script src="chart.js"></script>`),
			PageScripts: []string{"admin-dashboard.js"},
			IsAdmin:     true,
		})
	})
	r.Get("/texts", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "texts", PageData{
			Title:       "Reading · Vocab Trainer",
			ActiveNav:   "texts",
			PageScripts: []string{"train-answer.js", "train-result.js", "texts.js"},
			IsAdmin:     checkIsAdmin(r, store),
		})
	})
	r.Get("/pinyin", func(w http.ResponseWriter, r *http.Request) {
		renderTemplate(w, "pinyin", PageData{
			Title:       "Pinyin Listening · Vocab Trainer",
			ActiveNav:   "pinyin",
			PageScripts: []string{"pinyin.js"},
			IsAdmin:     checkIsAdmin(r, store),
		})
	})
	r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
		fileServer.ServeHTTP(w, r)
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := ":" + port
	srv := newServer(addr, r)

	// Background import jobs: resumes jobs a restart interrupted, then waits
	// for new ones. Stopped on shutdown; a job it leaves running is resumed on
	// the next start.
	importCtx, stopImports := context.WithCancel(context.Background())
	defer stopImports()
	go importWorker.Run(importCtx)
	go textWorker.Run(importCtx)

	// Start the server in the background so the main goroutine can wait for a
	// shutdown signal and drain in-flight requests gracefully.
	serverErr := make(chan error, 1)
	go func() {
		log.Printf("Vocabulary Trainer listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		log.Fatalf("Server error: %v", err)
	case sig := <-stop:
		log.Printf("Received %s — shutting down gracefully", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Fatalf("Graceful shutdown failed: %v", err)
		}
		log.Printf("Shutdown complete")
	}
}

// newServer builds the HTTP server with conservative timeouts so a slow or
// stalled client cannot tie up the single SQLite connection indefinitely.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// envInt reads an integer env var, returning fallback if unset or invalid.
func envInt(name string, fallback int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func serveFileFromFS(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open(name)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	f.Close()
	http.ServeFileFS(w, r, fsys, name)
}

// noDirListingFS hides directories that have no index.html, so
// http.FileServer answers 404 instead of an auto-generated listing.
type noDirListingFS struct{ fs.FS }

func (f noDirListingFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.IsDir() {
		if _, err := fs.Stat(f.FS, path.Join(name, "index.html")); err != nil {
			file.Close()
			return nil, fs.ErrNotExist
		}
	}
	return file, nil
}

// methodNotAllowed answers 405 with each allowed method once in Allow. chi's
// default handler repeats a method when a static route and the "/*"
// catch-all both match the path.
func methodNotAllowed(routes chi.Routes) http.HandlerFunc {
	methods := []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace,
	}
	return func(w http.ResponseWriter, r *http.Request) {
		for _, m := range methods {
			if routes.Match(chi.NewRouteContext(), m, r.URL.Path) {
				w.Header().Add("Allow", m)
			}
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
