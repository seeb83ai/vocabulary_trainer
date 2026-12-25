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
	hmmH := &handlers.HMMHandler{Store: store, DeepLAPIKey: translateH.APIKey, DeepLBaseURL: translateH.BaseURL}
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
	ipLimiter := handlers.NewRateLimiter(authPerMin, time.Minute)
	userLimiter := handlers.NewRateLimiter(userPerMin, time.Minute)
	expensiveLimiter := handlers.NewRateLimiter(expensivePerMin, time.Minute)

	// Issue reporting is tightly limited per user AND per IP to deter spam.
	githubIssuePerMin := envInt("RATE_LIMIT_GITHUB_ISSUE_PER_MIN", 5)
	log.Printf("Rate limit per minute: github-issues=%d (per user and per IP)", githubIssuePerMin)
	githubIssueUserLimiter := handlers.NewRateLimiter(githubIssuePerMin, time.Minute)
	githubIssueIPLimiter := handlers.NewRateLimiter(githubIssuePerMin, time.Minute)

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

	// IP-based limiter for credential and account-creation endpoints (tight
	// budget to slow brute-force and enumeration).
	ipLimit := handlers.RateLimitMiddleware(ipLimiter, handlers.IPKey())
	expensiveLimit := handlers.RateLimitMiddleware(expensiveLimiter, handlers.UserOrIPKey())

	// Stack a per-user and a per-IP limiter on issue submission so both
	// dimensions are enforced independently.
	githubIssueIPLimit := handlers.RateLimitMiddleware(githubIssueIPLimiter, handlers.IPKey())
	githubIssueUserLimit := handlers.RateLimitMiddleware(githubIssueUserLimiter, func(r *http.Request) string {
		if uid := handlers.UserIDFromContext(r.Context()); uid > 0 {
			return "u:" + strconv.FormatInt(uid, 10)
		}
		return ""
	})

	// API routes. Cap JSON request bodies so an unbounded upload cannot
	// exhaust memory; oversized bodies make the JSON decoders fail with 400.
	maxBodyBytes := int64(envInt("MAX_BODY_BYTES", 1<<20))
	log.Printf("Max request body: %d bytes (set MAX_BODY_BYTES to change)", maxBodyBytes)
	r.Route("/api", func(r chi.Router) {
		r.Use(handlers.MaxBytes(maxBodyBytes))
		r.Get("/auth/status", handlers.AuthStatus(authH))
		// Public demo quiz for the landing page (stateless, no user data).
		r.Get("/demo/cards", demoH.Cards)
		r.Post("/demo/answer", demoH.Answer)
		r.With(ipLimit).Post("/login", authH.Login)
		r.Post("/logout", authH.Logout)
		r.With(ipLimit).Post("/register", authH.Register)
		r.With(ipLimit).Get("/verify-email", authH.VerifyEmail)
		r.Get("/me", authH.Me)
		r.With(expensiveLimit).Post("/change-password", authH.ChangePassword)
		r.Get("/quiz/next", quizH.Next)
		r.Post("/quiz/answer", quizH.Answer)
		r.Post("/quiz/accept-correct", quizH.AcceptCorrect)
		r.Get("/quiz/langs", quizH.Langs)
		r.Post("/quiz/skip", quizH.Skip)
		r.Post("/quiz/acknowledge", quizH.Acknowledge)
		r.Post("/quiz/acknowledge-random", quizH.AcknowledgeRandom)
		r.Post("/quiz/advance", quizH.Advance)
		r.Get("/quiz/match-game", quizH.MatchGame)
		r.Post("/quiz/match-answer", quizH.MatchAnswer)
		r.Post("/quiz/difficult", quizH.FlagDifficult)
		r.Post("/quiz/difficult/clear", quizH.ClearDifficult)
		r.Get("/quiz/wrong-today", quizH.WrongToday)
		r.Post("/quiz/wrong-today/retrain", quizH.RetrainWrongToday)
		r.Get("/quiz/stats", quizH.Stats)
		r.Get("/quiz/daily-stats", quizH.DailyStats)
		r.Get("/quiz/word-stats", quizH.WordStats)
		r.Get("/quiz/due-date-distribution", quizH.DueDateDistribution)
		r.Post("/quiz/record-time", quizH.RecordTime)
		r.Route("/words", func(r chi.Router) {
			r.Get("/", wordsH.List)
			r.Post("/", wordsH.Create)
			r.Get("/export", wordsH.Export)
			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", wordsH.GetByID)
				r.Put("/", wordsH.Update)
				r.Delete("/", wordsH.Delete)
				r.Post("/translations", wordsH.AddTranslation)
				r.Post("/review", wordsH.MarkReview)
				r.Delete("/review", wordsH.ClearReview)
				r.Post("/known", wordsH.SetKnown)
				r.Post("/reset", wordsH.ResetProgress)
				r.Get("/library-diff", wordsH.LibraryDiff)
				r.Post("/reset-library", wordsH.ResetToLibrary)
				r.Get("/hmm/context", hmmH.GetSceneContext)
				r.Put("/hmm", hmmH.SaveScene)
				r.Delete("/hmm", hmmH.DeleteScene)
				r.With(expensiveLimit).Post("/hmm/generate-scene", llmH.GenerateScene)
			})
		})
		r.Get("/tags", wordsH.ListTags)
		r.With(expensiveLimit).Post("/sentences/generate", llmH.GenerateSentences)
		r.Get("/texts", textsH.List)
		r.With(expensiveLimit).Post("/texts", textsH.Create)
		r.Put("/texts/subtitles", textsH.PutSubtitles)
		r.Get("/texts/{id}", textsH.Get)
		r.Delete("/texts/{id}", textsH.Delete)
		r.With(expensiveLimit).Post("/texts/{id}/retry", textsH.Retry)
		r.Post("/texts/{id}/read", textsH.MarkRead)
		r.Get("/texts/{id}/sentences/{pos}/audio", textsH.Audio)
		r.Get("/import/source-tags", importH.SourceTags)
		r.Get("/import/preview", importH.Preview)
		r.Post("/import", importH.Import)
		r.Get("/import/jobs", importH.ActiveJobs)
		r.Get("/import/lists", importH.Lists)
		r.Get("/import/jobs/{id}", importH.Job)
		r.Get("/tags/details", tagsH.Details)
		r.Put("/tags/{name}", tagsH.Update)
		r.Get("/audio/{id}", audioH.ServeAudio)
		r.Get("/audio/component/{char}", audioH.ServeComponentAudio)
		r.Get("/audio/text", audioH.ServeTextAudio)
		r.Get("/mismatches", mismatchH.List)
		r.Get("/hanzi/decompose", hanziH.Decompose)
		r.Post("/pinyin", handlers.Pinyin)
		r.Post("/chinese-forms", translateH.ChineseForms)
		r.Route("/hmm", func(r chi.Router) {
			r.Get("/actors", hmmH.GetActors)
			r.Put("/actors/{initial}", hmmH.UpdateActor)
			r.Get("/locations", hmmH.GetLocations)
			r.Put("/locations/{final}", hmmH.UpdateLocation)
			r.Get("/tone-rooms", hmmH.GetToneRooms)
			r.Put("/tone-rooms/{tone}", hmmH.UpdateToneRoom)
			r.Get("/props", hmmH.GetProps)
			r.Put("/props", hmmH.UpsertProp)
			r.Delete("/props/{radical}", hmmH.DeleteProp)
			r.Get("/breakdown", hmmH.GetBreakdown)
		})
		r.Get("/pinyin-quiz/next", pinyinQuizH.Next)
		r.Post("/pinyin-quiz/answer", pinyinQuizH.Answer)
		r.Get("/pinyin-quiz/stats", pinyinQuizH.Stats)
		r.Get("/pinyin-quiz/daily-stats", pinyinQuizH.DailyStats)
		r.Get("/pinyin-quiz/audio/{filename}", pinyinQuizH.ServeAudio)
		r.Get("/pinyin-quiz/tags", pinyinQuizH.ListTags)
		r.Post("/hmm-quiz/answer", hmmQuizH.Answer)
		r.Post("/hmm-quiz/skip", hmmQuizH.Skip)
		r.Get("/components", componentH.List)
		r.Get("/components/coverage", componentH.Coverage)
		r.Post("/component/answer", componentH.Answer)
		r.Post("/component/accept-correct", componentH.AcceptCorrect)
		r.Post("/component/seen", componentH.Seen)
		r.Post("/component/skip", componentH.Skip)
		r.Get("/component/stats", componentH.Stats)
		r.Get("/component/due-date-distribution", componentH.DueDateDistribution)
		r.Post("/components/{char}/review", componentH.Review)
		r.Delete("/components/{char}/review", componentH.ClearReview)
		r.Put("/components/{char}/translation", componentH.UpdateTranslation)
		r.Get("/components/{char}/translations", componentH.GetTranslations)
		r.Get("/components/{char}/hmm-scene", componentH.GetHMMScene)
		r.Put("/components/{char}/hmm-scene", componentH.PutHMMScene)
		r.Delete("/components/{char}/hmm-scene", componentH.DeleteHMMScene)
		r.Get("/components/{char}/hmm/context", componentH.GetComponentHMMContext)
		r.Put("/components/{char}/hmm", componentH.SaveCompScene)
		r.With(expensiveLimit).Post("/components/{char}/hmm/generate-scene", llmH.GenerateCompScene)
		r.Get("/settings", settingsH.Get)
		r.Patch("/settings", settingsH.Patch)
		r.Put("/settings/api-keys", settingsH.PutAPIKeys)
		r.Put("/settings/ui-lang", settingsH.PutUILang)
		r.Patch("/training-filters", settingsH.PatchTrainingFilters)
		r.Post("/settings/backfill-subwords", settingsH.BackfillSubwords)
		r.Get("/config", translateH.Config(translateH.APIKey != "", llmClient != nil))
		r.With(expensiveLimit).Post("/translate", translateH.Translate)
		r.Get("/github/config", githubH.ConfigFlag)
		r.With(handlers.RequireAdmin(store)).Get("/admin/overview", adminH.Overview)
	})

	// Issue submission is registered outside the /api group so it can carry a
	// larger body limit than MAX_BODY_BYTES (screenshots are several MB). It
	// still inherits the global auth + per-user rate-limit middleware.
	githubMaxBytes := int64(envInt("GITHUB_ISSUE_MAX_BODY_MB", 6)) << 20
	log.Printf("Max issue-report body: %d bytes (set GITHUB_ISSUE_MAX_BODY_MB to change)", githubMaxBytes)
	r.With(handlers.MaxBytes(githubMaxBytes)).
		With(githubIssueIPLimit).
		With(githubIssueUserLimit).
		Post("/api/github/issues", githubH.Create)

	// The CSV upload is registered outside the /api group so it can carry a
	// larger body limit than MAX_BODY_BYTES. It caps its own upload with
	// CSV_MAX_UPLOAD_MB.
	r.With(expensiveLimit).Post("/api/words/upload-csv", uploadCSVH.UploadCSV)

	// The Anki import is registered outside the /api group so it can carry a
	// larger body limit than MAX_BODY_BYTES (a deck file, or the reviewed
	// words of a big deck). Parse caps its own upload.
	r.With(expensiveLimit).Post("/api/words/anki/parse", ankiH.Parse)
	r.With(handlers.MaxBytes(int64(ankiMaxMB)<<20)).
		With(expensiveLimit).
		Post("/api/words/anki/import", ankiH.Import)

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
