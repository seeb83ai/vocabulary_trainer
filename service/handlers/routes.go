package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// API holds the handlers and limits of all API routes. The server and the
// handler tests both call Register, so the tests check the real routes.
type API struct {
	Auth       *AuthHandler
	Demo       *DemoHandler
	Quiz       *QuizHandler
	Words      *WordsHandler
	UploadCSV  *UploadCSVHandler
	Anki       *AnkiHandler
	Import     *ImportHandler
	Tags       *TagsHandler
	LLM        *LLMHandler
	Texts      *TextsHandler
	Audio      *AudioHandler
	Mismatches *MismatchesHandler
	Hanzi      *HanziHandler
	Translate  *TranslateHandler
	HMM        *HMMHandler
	HMMQuiz    *HMMQuizHandler
	PinyinQuiz *PinyinQuizHandler
	Components *ComponentHandler
	Settings   *SettingsHandler
	GitHub     *GitHubHandler
	Admin      *AdminHandler

	// Rate limits per minute: login, register and verify-email per IP,
	// expensive routes per user, issue reports per user and per IP.
	AuthPerMin, ExpensivePerMin, IssuesPerMin int
	// Body limits in bytes. MaxBodyBytes is for all routes that have no
	// larger limit of their own.
	MaxBodyBytes, IssueMaxBytes, AnkiMaxBytes int64
}

// Register adds all API routes to r. The caller adds the global middleware
// (auth, usage tracking, limit per user) before the call. Register creates one
// limiter per limit, so the routes that share a limit share one budget.
func (a API) Register(r chi.Router) {
	// IP-based limiter for credential and account-creation endpoints (tight
	// budget to slow brute-force and enumeration).
	ipLimit := RateLimitMiddleware(NewRateLimiter(a.AuthPerMin, time.Minute), IPKey())
	expensiveLimit := RateLimitMiddleware(NewRateLimiter(a.ExpensivePerMin, time.Minute), UserOrIPKey())

	// Stack a per-user and a per-IP limiter on issue submission so both
	// dimensions are enforced independently.
	issueIPLimit := RateLimitMiddleware(NewRateLimiter(a.IssuesPerMin, time.Minute), IPKey())
	issueUserLimit := RateLimitMiddleware(NewRateLimiter(a.IssuesPerMin, time.Minute), func(r *http.Request) string {
		if uid := UserIDFromContext(r.Context()); uid > 0 {
			return "u:" + strconv.FormatInt(uid, 10)
		}
		return ""
	})

	// Cap JSON request bodies so an unbounded upload cannot exhaust memory;
	// oversized bodies make the JSON decoders fail with 400.
	r.Route("/api", func(r chi.Router) {
		r.Use(MaxBytes(a.MaxBodyBytes))
		r.Get("/auth/status", AuthStatus(a.Auth))
		// Public demo quiz for the landing page (stateless, no user data).
		r.Get("/demo/cards", a.Demo.Cards)
		r.Post("/demo/answer", a.Demo.Answer)
		r.With(ipLimit).Post("/login", a.Auth.Login)
		r.Post("/logout", a.Auth.Logout)
		r.With(ipLimit).Post("/register", a.Auth.Register)
		r.With(ipLimit).Get("/verify-email", a.Auth.VerifyEmail)
		r.Get("/me", a.Auth.Me)
		r.With(expensiveLimit).Post("/change-password", a.Auth.ChangePassword)
		r.Get("/quiz/next", a.Quiz.Next)
		r.Post("/quiz/answer", a.Quiz.Answer)
		r.Post("/quiz/accept-correct", a.Quiz.AcceptCorrect)
		r.Get("/quiz/langs", a.Quiz.Langs)
		r.Post("/quiz/skip", a.Quiz.Skip)
		r.Post("/quiz/acknowledge", a.Quiz.Acknowledge)
		r.Post("/quiz/acknowledge-random", a.Quiz.AcknowledgeRandom)
		r.Post("/quiz/advance", a.Quiz.Advance)
		r.Get("/quiz/match-game", a.Quiz.MatchGame)
		r.Post("/quiz/match-answer", a.Quiz.MatchAnswer)
		r.Post("/quiz/difficult", a.Quiz.FlagDifficult)
		r.Post("/quiz/difficult/clear", a.Quiz.ClearDifficult)
		r.Get("/quiz/wrong-today", a.Quiz.WrongToday)
		r.Post("/quiz/wrong-today/retrain", a.Quiz.RetrainWrongToday)
		r.Get("/quiz/stats", a.Quiz.Stats)
		r.Get("/quiz/daily-stats", a.Quiz.DailyStats)
		r.Get("/quiz/word-stats", a.Quiz.WordStats)
		r.Get("/quiz/due-date-distribution", a.Quiz.DueDateDistribution)
		r.Post("/quiz/record-time", a.Quiz.RecordTime)
		r.Route("/words", func(r chi.Router) {
			r.Get("/", a.Words.List)
			r.Post("/", a.Words.Create)
			r.Get("/export", a.Words.Export)
			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", a.Words.GetByID)
				r.Put("/", a.Words.Update)
				r.Delete("/", a.Words.Delete)
				r.Post("/translations", a.Words.AddTranslation)
				r.Post("/review", a.Words.MarkReview)
				r.Delete("/review", a.Words.ClearReview)
				r.Post("/known", a.Words.SetKnown)
				r.Post("/reset", a.Words.ResetProgress)
				r.Get("/library-diff", a.Words.LibraryDiff)
				r.Post("/reset-library", a.Words.ResetToLibrary)
				r.Get("/hmm/context", a.HMM.GetSceneContext)
				r.Put("/hmm", a.HMM.SaveScene)
				r.Delete("/hmm", a.HMM.DeleteScene)
				r.With(expensiveLimit).Post("/hmm/generate-scene", a.LLM.GenerateScene)
			})
		})
		r.Get("/tags", a.Words.ListTags)
		r.With(expensiveLimit).Post("/sentences/generate", a.LLM.GenerateSentences)
		r.Get("/texts", a.Texts.List)
		r.With(expensiveLimit).Post("/texts", a.Texts.Create)
		r.Put("/texts/subtitles", a.Texts.PutSubtitles)
		r.Get("/texts/{id}", a.Texts.Get)
		r.Delete("/texts/{id}", a.Texts.Delete)
		r.With(expensiveLimit).Post("/texts/{id}/retry", a.Texts.Retry)
		r.Post("/texts/{id}/read", a.Texts.MarkRead)
		r.Get("/texts/{id}/sentences/{pos}/audio", a.Texts.Audio)
		r.Get("/import/source-tags", a.Import.SourceTags)
		r.Get("/import/preview", a.Import.Preview)
		r.Post("/import", a.Import.Import)
		r.Get("/import/jobs", a.Import.ActiveJobs)
		r.Get("/import/lists", a.Import.Lists)
		r.Get("/import/jobs/{id}", a.Import.Job)
		r.Get("/tags/details", a.Tags.Details)
		r.Put("/tags/{name}", a.Tags.Update)
		r.Get("/audio/{id}", a.Audio.ServeAudio)
		r.Get("/audio/component/{char}", a.Audio.ServeComponentAudio)
		r.Get("/audio/text", a.Audio.ServeTextAudio)
		r.Get("/mismatches", a.Mismatches.List)
		r.Get("/hanzi/decompose", a.Hanzi.Decompose)
		r.Post("/pinyin", Pinyin)
		r.Post("/chinese-forms", a.Translate.ChineseForms)
		r.Route("/hmm", func(r chi.Router) {
			r.Get("/actors", a.HMM.GetActors)
			r.Put("/actors/{initial}", a.HMM.UpdateActor)
			r.Get("/locations", a.HMM.GetLocations)
			r.Put("/locations/{final}", a.HMM.UpdateLocation)
			r.Get("/tone-rooms", a.HMM.GetToneRooms)
			r.Put("/tone-rooms/{tone}", a.HMM.UpdateToneRoom)
			r.Get("/props", a.HMM.GetProps)
			r.Put("/props", a.HMM.UpsertProp)
			r.Delete("/props/{radical}", a.HMM.DeleteProp)
			r.Get("/breakdown", a.HMM.GetBreakdown)
		})
		r.Get("/pinyin-quiz/next", a.PinyinQuiz.Next)
		r.Post("/pinyin-quiz/answer", a.PinyinQuiz.Answer)
		r.Get("/pinyin-quiz/stats", a.PinyinQuiz.Stats)
		r.Get("/pinyin-quiz/daily-stats", a.PinyinQuiz.DailyStats)
		r.Get("/pinyin-quiz/audio/{filename}", a.PinyinQuiz.ServeAudio)
		r.Get("/pinyin-quiz/tags", a.PinyinQuiz.ListTags)
		r.Post("/hmm-quiz/answer", a.HMMQuiz.Answer)
		r.Post("/hmm-quiz/skip", a.HMMQuiz.Skip)
		r.Get("/components", a.Components.List)
		r.Get("/components/coverage", a.Components.Coverage)
		r.Post("/component/answer", a.Components.Answer)
		r.Post("/component/accept-correct", a.Components.AcceptCorrect)
		r.Post("/component/seen", a.Components.Seen)
		r.Post("/component/skip", a.Components.Skip)
		r.Get("/component/stats", a.Components.Stats)
		r.Get("/component/due-date-distribution", a.Components.DueDateDistribution)
		r.Post("/components/{char}/review", a.Components.Review)
		r.Delete("/components/{char}/review", a.Components.ClearReview)
		r.Put("/components/{char}/translation", a.Components.UpdateTranslation)
		r.Get("/components/{char}/translations", a.Components.GetTranslations)
		r.Get("/components/{char}/hmm-scene", a.Components.GetHMMScene)
		r.Put("/components/{char}/hmm-scene", a.Components.PutHMMScene)
		r.Delete("/components/{char}/hmm-scene", a.Components.DeleteHMMScene)
		r.Get("/components/{char}/hmm/context", a.Components.GetComponentHMMContext)
		r.Put("/components/{char}/hmm", a.Components.SaveCompScene)
		r.With(expensiveLimit).Post("/components/{char}/hmm/generate-scene", a.LLM.GenerateCompScene)
		r.Get("/settings", a.Settings.Get)
		r.Patch("/settings", a.Settings.Patch)
		r.Put("/settings/api-keys", a.Settings.PutAPIKeys)
		r.Put("/settings/ui-lang", a.Settings.PutUILang)
		r.Patch("/training-filters", a.Settings.PatchTrainingFilters)
		r.Post("/settings/backfill-subwords", a.Settings.BackfillSubwords)
		r.Get("/config", a.Translate.Config(a.Translate.APIKey != "", a.LLM.Client != nil))
		r.With(expensiveLimit).Post("/translate", a.Translate.Translate)
		r.Get("/github/config", a.GitHub.ConfigFlag)
		r.With(RequireAdmin(a.Admin.Store)).Get("/admin/overview", a.Admin.Overview)
	})

	// Issue submission is registered outside the /api group so it can carry a
	// larger body limit than MAX_BODY_BYTES (screenshots are several MB). It
	// still inherits the global auth + per-user rate-limit middleware.
	r.With(MaxBytes(a.IssueMaxBytes)).
		With(issueIPLimit).
		With(issueUserLimit).
		Post("/api/github/issues", a.GitHub.Create)

	// The CSV upload is registered outside the /api group so it can carry a
	// larger body limit than MAX_BODY_BYTES. It caps its own upload with
	// CSV_MAX_UPLOAD_MB.
	r.With(expensiveLimit).Post("/api/words/upload-csv", a.UploadCSV.UploadCSV)

	// The Anki import is registered outside the /api group so it can carry a
	// larger body limit than MAX_BODY_BYTES (a deck file, or the reviewed
	// words of a big deck). Parse caps its own upload.
	r.With(expensiveLimit).Post("/api/words/anki/parse", a.Anki.Parse)
	r.With(MaxBytes(a.AnkiMaxBytes)).
		With(expensiveLimit).
		Post("/api/words/anki/import", a.Anki.Import)
}
