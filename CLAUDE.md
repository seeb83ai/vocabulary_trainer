# CLAUDE.md — Agent instructions for vocabulary_trainer

## Project overview

A self-hosted Chinese–English vocabulary trainer (Go backend + vanilla JS frontend, SQLite, SM-2 spaced repetition).
README.md is a short landing page. Details live in `docs/`: `features.md`, `scheduling.md`, `configuration.md`,
`self-hosting.md`, `data-import.md`, `api.md` and `development.md`.

## Workflow

**Always plan before implementing.**
For any non-trivial change (new feature, multi-file edit, architectural decision), propose an approach and
wait for approval before writing code. For small isolated fixes (typo, obvious one-liner bug) you may proceed directly.

**Bugs discovered during a task:** point them out and ask before fixing. Never silently fix code outside
the scope of the current task.

**Always write a failing test first** Before any production code is changed, implement a test first. Ensure that it is failing.

**TDD: Implement code changes to fix the failing tests** Only AFTER a new or changes test failed, implement the needed production code changed to make the test succeed. Then write the next failing test to continue

**E2E-first TDD cycle** For any user-visible feature, follow this three-step cycle:
1. **Write a failing E2E test** (`e2e/*.spec.js`) that describes the user-visible behaviour end-to-end. Run `make test-e2e` and confirm it fails.
2. **Write failing unit tests and implement the feature** using the existing unit-test TDD loop (`go test ./...` → red → green per the rules below).
3. **Validate the E2E test passes** — run `make test-e2e` again; it must now be green.

**PR screenshots for frontend changes:** If a change touches any file under `service/frontend/`, reuse the E2E
test(s) from step 1 to capture reviewer-facing screenshots instead of a separate script:
1. In the relevant `e2e/*.spec.js` test, call `captureForPR(page, '<name>')` (import from `e2e/helpers/screenshot.js`)
   at each UI state worth showing a reviewer — including any interaction needed to reach it (opening a modal/layover,
   submitting a form, etc). The call is a no-op unless `PR_SCREENSHOTS=1` is set, so normal `make test-e2e` / CI runs
   are unaffected.
2. Run `make screenshots-pr FILE=e2e/<spec>.spec.js` to generate the PNGs into `pr-screenshots/`.
3. `git add` the relevant `pr-screenshots/*.png` files, commit, and push the branch **before** embedding them —
   the PR description must reference an image that already exists on GitHub.
4. Run `./scripts/pr-screenshot-url.sh pr-screenshots/<name>.png [more.png ...]` and paste its stdout output
   directly into the PR description. It builds the correct **absolute** `raw.githubusercontent.com` URL for
   the current branch and verifies each one resolves (exits non-zero with a diagnostic on stderr if not —
   most commonly because the file wasn't committed/pushed yet). Do **not** hand-write the markdown or use a
   relative path like `pr-screenshots/vocab-list.png`: PR/issue description text isn't tied to a git ref
   (unlike files GitHub renders from the repo browser, e.g. `README.md`), so GitHub cannot resolve a relative
   path there — it silently renders as a dead link instead of an image.
5. Skip this for changes with no visual/rendered-output difference (pure logic, backend-only, refactors).

**Redesigns update the standing screenshots:** If a change alters how existing pages look (a redesign, a new
layout, a restyled component), you must also regenerate the standing screenshots in the same PR:
1. Run `make screenshots-readme` to update the images in `images/` (used by `README.md`).
2. Run `make screenshots-landing` to update the teaser images in `service/frontend/landing/teasers/` (used by the landing page).
3. If a spec fails because a selector no longer exists, fix `e2e-screenshots/capture.spec.js` or
   `e2e-screenshots/landing.spec.js`. Do not delete the image or leave the old one.
4. Look at every changed image. Each image must show the same scene and input as before.
5. If a scene no longer exists or looks different in a way that changes its meaning, update the matching
   `teaser.json` text and alt text. If you add or remove a teaser image, run `make generate-landing`.
6. The GitHub and terminal teaser images (`110-open-source`, `120-self-hosted`) are not app screens.
   Keep them as they are.

CI (a step in the `Lint` job in `.github/workflows/test.yml`, backed by `scripts/check-pr-screenshots.sh`)
report-only-checks every PR: if it touches `service/frontend/` but adds/updates no `pr-screenshots/*.png`, the
step fails (visible in the `Lint` job log, not a merge gate). It also nudges — without failing — when a
page-specific file changed (`train-*.js`, `vocab-*.js`, `stats.js`, `pinyin.js`, `mnemonics.js`/`hmm-builder.js`,
`mismatches.js`, `settings.js`) but no changed screenshot filename mentions that page.

A second step in the `Lint` job (backed by `scripts/check-standing-screenshots.sh`, tested by
`scripts/test-check-standing-screenshots.sh`) is also report-only. If a PR changes `service/frontend/*.css` or
`*.html`, it fails unless both `images/*.png` and `service/frontend/landing/teasers/**/*.png` changed. Ignore it
when the change does not alter how existing pages look.

## Testing rules

**Mandatory:** Every code change that adds or modifies a function, DB query, or HTTP endpoint **must** include
corresponding test additions or updates in the same commit. Do not consider a task done until new tests cover
the changed behaviour.

### Go tests
- Use the **standard library only** (`testing` package). Do not add testify or any other assertion library.
- Use **in-memory SQLite** (`db.Open(":memory:")`) for all DB tests — never touch `data/vocab.db`.
- When you change a function, update or add tests in the same package (`_test.go` alongside the source file).
- When you add or change an HTTP endpoint, update the corresponding `service/handlers/<domain>_test.go`
  file (e.g. `quiz_test.go`, `words_test.go`).
  - Shared test setup (`newRouter()`, `newTestAPI()`, `newAPIRouter()`, `openTestDB`, auth fixtures) lives in
    `service/handlers/router_test.go`. `newRouter()` serves the real routes of `routes.go`. To test with another handler
    or limit, change the result of `newTestAPI()` and pass it to `newAPIRouter()`. Only a test of a middleware builds its own router.
- Run `cd service && go test ./... -count=1` before considering a task done.

### JS tests (Vitest)
- Add or update tests **only for pure/utility functions** (e.g. `escHtml`, `wordTier`, `buildFormPayload`,
  `normalizeAnswer`, answer-checking helpers). Skip DOM event handlers and async fetch flows.
- Load the function under test with `loadFrontend(files, names)` from `test-helpers/load-frontend.js`. It runs the
  shipped page scripts. Never copy a source function into a test file. Pass `{ html: '<page>.html' }` when a script
  needs the elements of its page, and `{ fetch: pendingFetch }` when it sends a request at load time.
- When a rule exists in Go and in JS (tiers, answer checking, tag groups, …), put its cases in a JSON file in
  `testdata/` next to the Go code. The Go test and the Vitest test both read this file.
- Test files live in `service/frontend/` as `*.test.js`.
- Run `npm test` to verify.

### E2E tests (Playwright)
- Test files live in `e2e/` as `*.spec.js`.
- The server is started automatically by `e2e/global-setup.js` (builds Go binary, starts on port 18080 with a fresh temp SQLite DB, seeds test data via REST API).
- Auth state is pre-seeded by `globalSetup` and stored in `e2e/.auth/user.json`; use `test.use({ storageState: 'e2e/.auth/user.json' })` to start authenticated.
- Run `make test-e2e` (or `npm run test:e2e`) to execute the suite.
- Only test real user-visible flows (login, quiz, vocabulary CRUD). Do not E2E-test internal APIs already covered by Go handler tests.

### Pre-flight checklist

Before marking any task done:
1. `cd service && go test ./... -count=1` — no failures.
2. `npm test` — no failures (if JS was changed).
3. `make test-e2e` — no failures (if a user-visible flow was added or changed).
4. New API route registered in `API.Register` (`service/handlers/routes.go`) and nowhere else, with a row in `docs/api.md`.
5. The matching `docs/*.md` file updated if user-visible behaviour changed (see the README section below).
6. No SQL outside `service/db/` package.
7. New env var? Read in `main.go`, default documented in `docs/configuration.md`, logged with `log.Printf`.
8. `service/frontend/` touched? PR screenshots captured and embedded in the PR description (see PR screenshots rule above).
9. Redesign or visible restyle of existing pages? `make screenshots-readme` and `make screenshots-landing` re-run, and the new images are committed.

### What must be tested
| Change type | Required test |
|---|---|
| New DB query / Store method | Unit test in the corresponding `service/db/<domain>_test.go` file |
| Changed DB query | Update existing test or add regression test |
| New HTTP endpoint | Integration test in the corresponding `service/handlers/<domain>_test.go` file + register the route in `service/handlers/routes.go` |
| Changed HTTP endpoint behaviour | Update or extend existing handler test |
| New pure JS utility function | Unit test in the relevant `*.test.js` file |
| Changed pure JS utility function | Update or extend existing JS test |
| New or changed user-visible flow | E2E test in `e2e/*.spec.js` |

## README

Keep `README.md` short: pitch, quick start, one-line feature list, links. Put details in the matching `docs/` file:

| Change | File |
|---|---|
| New or changed user-visible feature | `docs/features.md` (add a one-liner to the README only for a major new feature) |
| New-word cap, gates, tiers, quiz-mode selection | `docs/scheduling.md` |
| New env var, auth or security behaviour, optional integration | `docs/configuration.md` (add the variable to the table) |
| Deployment, backups, upgrades, admin tools | `docs/self-hosting.md` |
| New CLI tool or flag | `docs/data-import.md` |
| New or changed API endpoint | `docs/api.md` (`TestRoutes_MatchAPIDocs` compares it with the registered routes) |
| New Makefile target, test or dev tooling | `docs/development.md` |

## Code style

- **No extra abstractions.** Don't add interfaces, wrapper types, middleware layers, or utility helpers
  unless they are used in at least two places.
- **Handlers use `*db.Store` directly.** Do not declare an interface for the store or for a part of it (issue #706).
  Exception: a function whose test needs a fake store, for example `textVocab` in `text_generator.go`. For a failed read
  or write, change the test database with `ExecForTest` (see `record_answer_test.go`). For a slow write, use a trigger
  that blocks (see `enter_training_test.go`).
- Match the style of the surrounding code exactly (package layout, error handling pattern, SQL style).
- SQL queries stay in `service/db/` — no SQL anywhere else. Each file in that package owns a logical domain (see File map).
- All datetime columns are scanned as `string` and parsed with `parseDateTime()` — never scan directly into `time.Time`.
- `db.SetMaxOpenConns(1)` is intentional (SQLite WAL). Collect all rows and call `rows.Close()` **before**
  issuing any follow-up query in the same function to avoid deadlocks.
- Do not add docstrings or comments to code you didn't change.

## Error handling

- Use `writeError(w, status, "message")` for all error responses (JSON shape: `{"error":"..."}`).
- Status codes: `400` malformed/missing input, `404` resource not found, `500` unexpected DB/IO failure, `503` optional feature not configured.
- Never return `200 OK` with an error body.

## Data invariants

- Every zh word **must have at least one translation in any language (EN or DE)**. `CreateWord` and `UpdateWord` enforce this
  at the handler layer. A word with only DE translations and no EN is valid.
- SM-2 progress rows are initialised for every word (zh and en) at creation time via `initSM2`.
  Quiz logic only reads/writes progress for zh words.
- What a user edits belongs to that user. A request of a user must not change rows of other users or of shared tables
  (`tags`, `hanzi_decomposition`, dictionaries, the library of user 1). `TestWrites_ChangeOnlyOwnData` checks every
  route that writes: add new routes there.

## Schema changes

The schema is managed by a timestamp-versioned migration system in `service/db/migrate/`.
A `schema_migrations` table records every applied migration by version (`int64`). Each
migration has a `version int64`, optional `sql` string, and optional `fn func(*sql.DB) error`.
Migrations run in ascending version order on startup; already-applied versions are skipped
individually (not by high-watermark), so out-of-order merges are safe.

To add a schema change:
1. Create `service/db/migrate/v<YYYYMMDDHHMMSS>_<slug>.go` using the current datetime
   (e.g. `v20260602143021_add_foo_column.go`).
2. In an `init()` function call `register(migration{version: <same timestamp as int64>, ...})`.
3. Use `CREATE ... IF NOT EXISTS` and `ALTER TABLE ... ADD COLUMN` with duplicate-column
   guards for idempotency. Dropping columns is allowed via `ALTER TABLE ... DROP COLUMN`
   with existence guards. Never rename or drop tables.

`TestNoDuplicateMigrationVersions` in `migrate_test.go` catches duplicate versions at CI
time. Existing migrations v01–v51 are unaffected (timestamps >> 51). Existing databases
are bootstrapped automatically: the old `schema_version` high-watermark is converted to
individual rows in `schema_migrations` on first run after the upgrade.

## Off-limits — do not change without explicit instruction

- **SM-2 algorithm parameters:** `QualityCorrect = 4`, `QualityWrong = 0`, and the EF formula in `sm2.Update`.
  These are calibrated values — don't adjust them speculatively.

## Key architecture decisions

- SM-2 progress is always tracked on the **zh word** (canonical unit). `word_id` in quiz responses is always the zh word ID.
- `GetNextCard` must filter `WHERE w.language = 'zh'` — EN words must never be returned as quiz prompts.
- `sm2_progress.is_known = 1` ("known" words) must never reach a quiz prompt. `wordPool` in `service/db/training_pool.go` is the only place with this rule: build every query that serves or counts training words on it. Known words still count in confusion/mismatch detection, as distractors, in the vocabulary list and in the total word count.
- Answer normalisation lives in `service/sm2/sm2.go` (`normalize`, `expandVariants`, `CheckAnswer`).
  Rules applied in order: lowercase + trim whitespace → strip trailing sentence punctuation (`。.！!？?`) →
  strip optional parenthesised segments → split on `/` or `,` for alternatives.
- Static frontend files are embedded in the binary via `//go:embed frontend` (from `service/main.go`). No separate build step.
- The import tools (`service/cmd/import`, `service/cmd/import-hsk`) call `db.Migrate()` for schema setup and can run
  independently of the main server.
- To add a new frontend page: create `service/frontend/<name>.html` (copy structure from `layout.html`), create `service/frontend/<name>.js`, add `r.Get("/<name>", ...)` in `main.go`. The `//go:embed frontend` directive picks up new files automatically — no build step. Add both files to the File map below.
- All configuration is env vars read in `service/main.go`. Always provide a documented default and log the effective value on startup. The routes of optional external features (API keys, etc.) are always registered. The handler answers `503` when the feature is not configured — see the LLM/DeepL/GitHub handlers for the pattern. Do not use the `flag` package in `main.go`; it is only for standalone CLI tools in `service/cmd/`.

## File map

### Core
| Path | Purpose |
|---|---|
| `service/main.go` | Env var configuration, handlers, global middleware, HTML page routes, embed directive |
| `service/models/models.go` | All shared structs and mode constants |
| `service/sm2/sm2.go` | SM-2 algorithm, `CheckAnswer`, `expandVariants`, `normalize` |
| `service/sm2/pinyin.go` | Pinyin tone mark conversion, answer parsing (`NumberedToToneMark`, `CheckPinyinAnswer`) |
| `service/sm2/bucket.go` | `AnswerBuckets` — answer buckets (`zh_only`, `pinyin`, `voice`, `voice_only`, `to_zh`) from the mode and the client's `pinyin_seen`/`audio_played` flags; `HelpBuckets` — pinyin reveal / play offered and used (`play_pressed`) |
| `service/sm2/tier.go` | `ClassifyTier` and the tier thresholds. `tierFilter` in `db/words.go` builds its SQL from them. The cases in `service/sm2/testdata/tier_cases.json` pin the boundaries |
| `service/sm2/lapse.go` | `RecordReview` — lapse counters (`lapses`, `consecutive_lapses`) for the leech warning and the lapsed-words baseline |

### Database (`service/db/`)
| Path | Purpose |
|---|---|
| `service/db/db.go` | `Store`, `Open`, `Close`, `parseDateTime`, `upsertWord`, `initSM2` |
| `service/db/migrate.go` | Version-based schema migrations (`Migrate()`, `migrations` slice) |
| `service/db/users.go` | User CRUD, email verification, password update, user settings: `settingColumns` (one line per setting of `PATCH /api/settings`, builds the SELECT and the UPDATE), `PatchUserSettings` (read, change and write in one transaction) |
| `service/db/sessions.go` | Server-side sessions (`CreateSession`, `GetSessionUserID`, `DeleteSession`); stores only the SHA-256 of the token; `UpdateUserPassword` deletes all sessions of the user |
| `service/db/words.go` | Word CRUD, `WordFilter` (search, filters and sort order of `GetWords`, for the list and the export), translation links, `GetNextCard`, `tierFilter`, `tagFilterSQL` (tag groups: OR in a group, AND between groups), `validSortExprs` |
| `service/db/word_intake.go` | `WordIntake` — saves a word from any source (*Add word* form, CSV, Anki). The only place with the rules for a word that the learner has (`IntakeOptions`: add or replace; it deletes nothing that the source does not have). `NormalizeWord` checks the limits for all sources (`InvalidWordError`). `addGlosses`, `replaceGlosses`, `linkOwnGlosses` |
| `service/db/tags.go` | Tag management — `GetAllTags`, `GetTagDetails`, `UpsertTagMeta` (a learner's description is in `user_tag_descriptions`, only the library user changes the shared tag row), `GetImportableSourceTags` |
| `service/db/training_pool.go` | `wordPool` — the words that training may use (not known, tags, tier) for all queries that serve or count words, `dueNow`/`dueToday`, `dueLadder` (search order for due words, components, mnemonics and pinyin) |
| `service/db/pacing.go` | `NewWordPacing` — decides if the user may get a new word now (daily cap, cap reset, baseline gates, cooldown), `ResetNewWordCap` (per user, in memory). `Next` and `Stats` use it |
| `service/db/enter_training.go` | The step "a word enters training": `EnterTraining` (progress, then components, then sub-words when `auto_subwords` is on), `EnterTrainingAsync` (*Got it*: components and sub-words in the background, `WaitForComponentInit` for tests), `StartQuickReview` (import with *Quick review*: progress only), `AcknowledgeWord` (the progress step alone). `CreateWord` uses its helpers inside its transaction |
| `service/db/quiz.go` | Core SM-2 progress — `GetSM2Progress`, `UpdateSM2Progress`, `GetStats`, prev-state, `SharesTranslation` |
| `service/db/record_answer.go` | The only place that saves a word answer: `RecordAnswer` (quiz, drill, match game) and `AcceptAnswer` (accept as correct), each in one transaction. `answerWritesBySource` lists which writes each source makes. Helpers inside the transaction take a `querier`, never `s.db` |
| `service/db/confusion.go` | Word/component confusion detection, resolution, mismatch history |
| `service/db/answer_stats.go` | Answer-bucket counters — `recordAnswerBuckets` (daily + monthly upsert, prunes daily rows > 30 days), `acceptAnswerBuckets` |
| `service/db/drill.go` | Difficult-word drill flagging (`FlagDifficultWords`, `GetNextDrillCard`) |
| `service/db/match_game.go` | Match-game candidate word queries |
| `service/db/stats.go` | `recordDailyStat`, `acceptDailyStat`, `GetTodaySessionInfo` (today's answers over words, components and mnemonic scenes), `GetDailyStatsHistory`, `GetWordStats`, `AdvanceDueDates` |
| `service/db/hanzi.go` | Hanzi decomposition queries (`hanziRows` is the only place that puts the decomposition a user typed over the shared dataset, `SaveUserHanziDecomposition`), zh-text translation lookups, `StoreTranslationForZhChar` |
| `service/db/components.go` | Component (hanzi) core CRUD/progress, `GetNextComponentCard`, `GetComponentList`. The only place that saves a component answer: `RecordComponentAnswer` (quiz, match game) and `AcceptComponentAnswer` (accept as correct), each in one transaction |
| `service/db/components_hmm.go` | Component HMM mnemonic scene storage |
| `service/db/components_confusion.go` | Component confusion detection |
| `service/db/components_stats.go` | Component stats history and coverage, `recordComponentStat`, `acceptComponentStat` |
| `service/db/components_test_helpers.go` | Test-only seed/set helpers for component tests |
| `service/db/cedict.go` | CC-CEDICT/HanDeDict segmentation (`segmentZhText`), `CreateSubwordsForWord`, `LookupDictionary`, `LookupPinyin`, `ImportDictionaryEntries` (replace/append a dictionary version) |
| `service/db/traditional.go` | Traditional form of zh words: `HasTraditionalData`, `TraditionalOf` (forms by word id), `ToSimplified` (typed traditional answer → simplified, hint picks an ambiguous char), `traditionalForms` (word-level dictionary forms, else char by char), `setLibraryTraditional`, `fillOwnTraditional` (NULL only), `traditionalExpr` (reference inherits the library form), `setTraditional` (override) |
| `service/db/translation_rank.go` | `computeTranslationRank` — scores an auto-derived translation gloss against `word_frequency_lang`; `linkTranslation` reads the `gloss_rank` cache first (rebuilt by `RebuildGlossRank`) |
| `service/db/words_batch.go` | `batchWriter` — prepared statements and word/tag ID caches for bulk writes (library refresh, references) |
| `service/db/library_conversion.go` | One-time startup conversion of copied words to library references (`LibraryConversionPending`, `BackupTo`, `ConvertToLibraryReferences` with before/after check) |
| `service/db/library.go` | Shared library (user 1) and library references: `RefreshLibrary`, `LibraryNeedsPrefill`, `ensureLibraryWords` (on-demand), `CreateReferences`, `setReferenceGlosses` (overrides), `ImportedLists`, `LibraryDiff`/`ResetToLibrary` — see ADR-0005 |
| `service/db/import_jobs.go` | Import job queue — `CreateImportJob`, `GetImportJob`, `ListActiveImportJobs`, `ListRunnableImportJobs`, progress and finish updates |
| `service/db/hmm.go` | HMM actors/locations/scenes/props, `saveScene` (scene of a word or a component, library names and their progress rows) |
| `service/db/hmm_quiz.go` | Mnemonic cards and progress: `GetNextDueHMMCard`, `SkipHMM`, `GetHMMStats`, `RecordHMMAnswer` (the only place that saves a mnemonic answer, in one transaction) |
| `service/db/pinyin.go` | Pinyin listening SQL — `GetNextPinyinCard`, distractors, progress, confusions |
| `service/db/sentence_generation.go` | `GetSentenceVocab` — focus words (known words of the tags, ordered by a `SentenceFocus*` option — all/hardest/mix-ups/frequent/recent — and, with even coverage, least used in sentences or texts first), mix-up pairs and allowed words for LLM sentence generation; `SentenceVocab.Check` (known words only, not a duplicate, builds pinyin), `SentenceVocab.Segments` (text segments for reading texts) |
| `service/db/texts.go` | Reading texts: `CreateText`, `GetText` (deleted words become unknown), `ListTexts`, `DeleteText`, `SaveTextResult`, `RetryText`, `MarkTextRead`, daily count, text jobs (`ListTextGenerateJobs`, `NextTextTTSJob`, `FinishTextTTSJob`), `textWordUses` (even coverage), subtitle modes |
| `service/db/funnel.go` | Signup → activation → retention funnel (`GetFunnelReport`) |
| `service/db/anki.go` | `ReadAnkiPackage` (Anki `.apkg`: `collection.anki21b` with zstd before `anki21`/`anki2`; schema 18 tables or schema 11 JSON; `unicase` collation), `GuessTranslationLang` (en/de by frequency rank) |
| `service/db/testdata/make_anki_fixtures.py` | Builds the real Anki test decks `anki-modern.apkg` / `anki-legacy.apkg` with the official `anki` Python package |

### Handlers (`service/handlers/`)
| Path | Purpose |
|---|---|
| `service/handlers/routes.go` | `API` — all handlers and limits; `Register` adds every `/api` route with its rate limit and body limit (used by `main.go` and the handler tests) |
| `service/handlers/words.go` | CRUD + `AddTranslation` handler, shared `writeJSON`/`writeError`/`parseID` |
| `service/handlers/quiz.go` | `QuizHandler`, `Next`, `Answer`, `Skip`, `Acknowledge`, `Advance`, `FlagDifficult` |
| `service/handlers/quiz_next.go` | The steps of `Next`: `parseNextRequest` (query parameters and settings), `sentenceCard`, `selectCard` (word, mnemonic or component with the earliest due date), `buildCard` (the response for the selected card), `selectWordMode` (question direction, also for sentence cards) |
| `service/handlers/quiz_judge.go` | `loadQuestion` — the word, settings, languages and correct texts of an answer, for `Answer` and `AcceptCorrect`. `judgeAnswer` — correct or not, mix-up, homophone, shared meaning, pinyin of the typed word (reads only, before the save). `saveMixUp` (after the save) |
| `service/handlers/quiz_translation_filter.go` | `loadTranslationsForCard`, `filterTranslationsForDisplay` — hides low-rank translations on quiz cards per user settings |
| `service/handlers/quiz_stats.go` | `DailyStats`, `WordStats`, `Stats`, `DueDateDistribution` |
| `service/handlers/quiz_matchgame.go` | `MatchGame`, `MatchAnswer` handlers |
| `service/handlers/components.go` | Component (hanzi) quiz handlers |
| `service/handlers/tags.go` | Tag detail and meta handlers |
| `service/handlers/auth.go` | Registration, login, email verification, password change |
| `service/handlers/pwned.go` | `isPasswordPwned` — HIBP k-anonymity leaked-password check for registration and password change (fails open) |
| `service/handlers/pinyin_quiz.go` | `PinyinQuizHandler`: `Next`, `Answer`, `Stats`, `ServeAudio` |
| `service/handlers/hmm.go` | HMM library (actors, locations, rooms, props) handlers, `parsePinyin` (syllable → actor, location, room) |
| `service/handlers/scene.go` | Mnemonic scene of a word or a component: `sceneSubject` (`wordSubject` checks the owner, `componentSubject`), scene context, `radicalGlosses` (primary language, English fallback, DeepL), save |
| `service/handlers/hmm_quiz.go` | HMM quiz `Next`, `Answer`, `Stats` handlers |
| `service/handlers/hanzi.go` | Hanzi decomposition API handler |
| `service/handlers/llm.go` | LLM-assisted features (scene generation, fill-translation) |
| `service/handlers/sentences.go` | `GenerateSentences` (LLM example sentences from known words, on `LLMHandler`), prompt and reply parsing |
| `service/handlers/texts.go` | `TextsHandler`: reading text endpoints (`/api/texts…`), `TEXT_DAILY_LIMIT`, one generating text per user |
| `service/handlers/text_generator.go` | `generateText` — LLM text from known words, per-sentence check with `SentenceVocab.Segments`, one retry for unknown words |
| `service/handlers/text_worker.go` | `TextWorker` — runs generate jobs and the throttled sentence TTS queue (one call per 3 s, backoff), resumes after a restart |
| `service/handlers/translate.go` | DeepL translation proxy handler |
| `service/handlers/mismatches.go` | Mismatch detection handler |
| `service/handlers/traditional.go` | `traditionalForms` (traditional forms when the user turned on `show_traditional`), `zhPromptModes` (card modes that show the hint before the answer), `addConfusionTraditional` |
| `service/handlers/anki.go` | `AnkiHandler`: `Parse` (upload once, cleaned notes, guessed field mapping, deck tag, existing words), `Import` (reviewed words, `existing` = add/replace) |
| `service/handlers/import.go` | Word list import handler — `Import` queues a job (202), `Job` and `ActiveJobs` report progress |
| `service/handlers/import_worker.go` | `ImportWorker` — runs queued import jobs in chunks, resumes interrupted jobs at startup |
| `service/handlers/demo.go` | Public landing-page demo quiz (stateless `Cards`, `Answer`) |
| `service/handlers/audio.go` | TTS audio of a text: `prepare` (cached file `t_{sha256}.mp3`, one speech call per text), `GenerateAsync`, `ConvertOldFiles` (at startup: gives files of older versions the new name), the serving handlers (words, components, and Chinese text such as a typed answer), `writeFileAtomic` |
| `service/handlers/github_issues.go` | In-app GitHub issue reporting (`Create`, `ConfigFlag`); optional, gated on `GITHUB_TOKEN`/`GITHUB_ISSUE_REPO` |

### Frontend (`service/frontend/`)
| Path | Purpose |
|---|---|
| `service/frontend/app.js` | `apiFetch` (15 s timeout, `timeoutMs` option, caller `signal`), request guards (`latestRequest` — newest request wins, also the scope of one word, component or card: give its signal to each loader, `withBusyButton`, `timeoutSignal`, `isAbortError`, `isTimeoutError`), `escHtml`, DOM helpers (`$`, `show`, `hide`, `setText`), app shell (More sheet, fullscreen), UI-language sync (`changeUILang`, `syncUILang`), report-issue dialog (with the last client error from `recordClientError`), audio (`playAudio`, `playComponentAudio`, `stopAudio` — one clip at a time), tag groups (`tagGroupKey`, `groupTags`, `renderTagGroups`, ⓘ `.tag-help` pop) |
| `service/frontend/i18n.js` | Internationalisation helpers |
| `service/frontend/demo.js` | Landing-page demo quiz widget |
| `service/frontend/intro-video.js` | Landing-page intro video: preview → dialog, landscape or portrait file from `service/frontend/landing/video/` |
| `service/frontend/credits.html`, `service/frontend/credits.js` | Public `/credits` page (sources and licenses, EN/DE/ZH); license texts in `service/frontend/licenses/` (served at `/licenses/`, checked by `TestCreditsLicenseLinksAreEmbedded`). Keep it and `THIRD_PARTY_NOTICES.md` up to date when you add a data source, font or library |
| `service/frontend/train-answer.js` | Answer-checking/normalization helpers |
| `service/frontend/train-audio.js` | Autoplay/audio playback logic |
| `service/frontend/train-settings.js` | Filters/settings/tags/language chips |
| `service/frontend/train-stats.js` | Streak/due-count display, difficult-drill mode |
| `service/frontend/train-result.js` | Answer-result rendering, character decomposition |
| `service/frontend/train-matchgame.js` | Post-answer match-game widget |
| `service/frontend/train-card.js` | Core load/show/submit quiz loop, page state, init |
| `service/frontend/onboarding-wizard.js` | First-vocabulary-setup wizard on the Train empty state (HSK version → level → optional topics → pace/preferences, then import) and the shared-library picker ("Import my own list instead", with *Upload CSV* / *Import Anki deck*; `wizardFileLangs` picks the meaning languages of the file) |
| `service/frontend/app.css` | Shared shell styles (self-hosted Plus Jakarta Sans / Noto Sans SC subset from `service/frontend/fonts/`) and wizard styles |
| `service/frontend/vocab-list.js` | Word table/pagination/filters, `wordFilterParams` (query for the list and the download), page init, sheet (`openVocabSheet`, `closeVocabSheet`) and `subjectSignal`, the scope of its open word or component (`endSubject`) |
| `service/frontend/vocab-form.js` | Add/edit/delete word form, translate/pinyin lookup |
| `service/frontend/vocab-tags.js` | Tag autocomplete for the edit form |
| `service/frontend/import-lists.js` | Shared library-list import helpers (multi-select, HSK version quick start, import job polling and progress) for onboarding, the train page banner and Vocabulary → Import |
| `service/frontend/vocab-import.js` | Tag-based import from the shared library (Import tab) |
| `service/frontend/csv-upload.js` | CSV upload dialog (builds its own markup, `openCsvUploadModal({onDone})`, loads the tag list itself) for Vocabulary and the onboarding library screen; pure helper `csvHeaderLangs` |
| `service/frontend/anki-import.js` | Anki deck import dialog (builds its own markup, `openAnkiImport({onDone})`): upload once, field mapping per note type, review list with check boxes and edits, add/replace for existing words; pure helpers `splitAnkiTranslations`, `ankiLangs`, `ankiRowsFromNotes`, `ankiImportPayload` |
| `service/frontend/vocab-sentences.js` | Generate sentences tab (tag selection, results with check boxes, add with a `_s` tag), `normalizeSentenceTag`, `sentenceWordPayload` |
| `service/frontend/texts.html`, `service/frontend/texts.js` | Reading page: text list (states, sort, focus filter, retry, delete), generate sheet, reader (pinyin/translation on/off/tap, word popup), player (play all, repeat, slow 0.7×); pure helpers `subtitleVisible`, `nextPlayable`, `textStatusLabel`, `generatePayload` |
| `service/frontend/vocab-download.js` | Vocabulary export/download; `buildDownload` (the CSV upload must be able to read the CSV file) |
| `service/frontend/vocab-components.js` | Components tab (hanzi component list/edit) |
| `service/frontend/stats.js` | Stats page logic |
| `service/frontend/settings.js` | Settings page logic |
| `service/frontend/pinyin.js` | Pinyin listening training state machine |
| `service/frontend/mnemonics.js` | HMM mnemonics page logic |
| `service/frontend/mismatches.js` | Mismatch review page logic |
| `service/frontend/hmm-builder.js` | HMM scene builder component: `loadHMMBuilder(containerId, apiPath, opts)` for a word (`/api/words/{id}`) or a component (`/api/components/{char}`). `opts.signal` is the scope of the word or component |
| `service/frontend/layout.html` | Shared nav/head template (copy into new pages) |

### CLI tools
| Path | Purpose |
|---|---|
| `service/cmd/import/main.go` | Standalone vocabulary import tool |
| `service/cmd/import-hsk/main.go` | Import HSK 2.0 (`hsk2-N`) / HSK 3.0 (`hsk3-N`) word lists into the shared library user |
| `service/cmd/import-pinyin/main.go` | Import pinyin MP3 files + seed `pinyin_sounds` table |
| `service/cmd/import-hanzi/main.go` | Import hanzi decomposition dataset |
| `service/cmd/import-cedict/main.go` | Import (replace, or `-append`) CC-CEDICT (`-lang en`) / HanDeDict (`-lang de`) for segmentation, dictionary lookup and the shared library; refreshes the library at the end |
| `service/cmd/fill-translations/main.go` | Backfill missing translations via LLM |
| `service/cmd/funnel/main.go` | Print the signup → activation → retention funnel |
| `service/cmd/e2e-seed-history/main.go` | Test-only: writes back-dated SM-2 progress, due dates and daily stats for the screenshot specs |
| `service/cmd/classify-topics/main.go` | Sort HSK + top-frequency words into `data/topics/<topic>.csv` lists with Claude (resumable) |
| `service/cmd/refresh-library/main.go` | Update the shared library's glosses from `cedict_entries` after a dictionary import |
| `service/cmd/import-topics/main.go` | Load `data/topics/<topic>.csv` into the shared library as importable `topic-<topic>` tags |

### E2E tests (`e2e/`)
| Path | Purpose |
|---|---|
| `e2e/global-setup.js` | Builds Go binary, starts server on port 18080 with temp SQLite, seeds test user + words |
| `e2e/global-teardown.js` | Kills server, removes temp SQLite file |
| `e2e/helpers/api.js` | `seedWord()`, `parseSetCookieHeaders()` helpers for setup scripts |
| `e2e/helpers/db.js` | Direct-SQLite seeding the REST API can't do (`seedYesterdayBucketSnapshot`, `seedReviewWord`, `getWordProgress`, `getTodayAnswerBuckets`, `makeWordDueNow`, `getWordDueDate`, `setWordDue`, `seedYesterdayAnswers`, `seedDueComponent`) |
| `e2e/auth.spec.js` | Browser tests: login page, registration, wrong password, auth redirect |
| `e2e/intro-video.spec.js` | Browser tests: landing-page intro video — preview above the demo box, portrait file on upright phones, close and stop, texts in EN/DE/ZH, playback and seeking |
| `e2e/pwned-password.spec.js` | Browser tests: leaked password blocked on registration and password change (browser and server check), login warning with *Change password* / *Continue* |
| `e2e/vocab.spec.js` | Browser tests: word list, add word, delete word |
| `e2e/quiz.spec.js` | Browser tests: quiz card display, answer submission, next card |
| `e2e/onboarding.spec.js` | Browser tests: setup wizard (4 steps, topics, known/review below-start words, saved settings), shared-library picker (any/all tags), CSV upload and Anki import from the library screen, training starts while the import runs |
| `e2e/import.spec.js` | Browser tests: Vocabulary → Import multi-select, tagging words the user already has, live import progress, library references (languages from settings, private edits), Your lists (update, include removed, library changes); runs the CLI tools against the E2E DB (`E2E_DB_PATH`) |
| `e2e/vocab-redesign.spec.js` | Browser tests: Vocabulary header/summary, filter chips, More filters + sort, row list, Add/Edit sheet (known/reset/delete), ⋯ menu, download with the filters of the list, phone layout |
| `e2e/library-redesign.spec.js` | Browser tests: Mismatches cards + client-side sort + count pill + empty state, last 30 days / All; Mnemonics tabs with filled counts, actor groups, auto-save (HMM API mocked) |
| `e2e/pinyin-redesign.spec.js` | Browser tests: Pinyin sticky bar + group chips, 2×2 options, wrong-answer result with all tones, done/empty states, phone layout, retry after a failed answer, *Enter* in an open dialog, sound stops on the next card (issue #738) (pinyin API mocked) |
| `e2e/stats-redesign.spec.js` | Browser tests: Stats summary tiles (streak vs training time), Levels bar + rows incl. Unseen, folded table, segmented tabs, phone layout |
| `e2e/train-redesign.spec.js` | Browser tests: Train session bar + session sheet, tier chip, More info box, mix-up layout, new-word card, inline match game, all-done week grid, error card |
| `e2e/shell.spec.js` | Browser tests: app shell (desktop sidebar, phone tab bar + More sheet, 4-tab variant), app language in Settings |
| `e2e/anki-import.spec.js` | Browser tests: Anki deck import from the Import tab and the ⋯ menu (real `.apkg` from `service/db/testdata/`), guessed field mapping, unchecked suspended notes, edit and uncheck rows, mapping change, existing words (badge, replace), phone layout |
| `e2e/word-intake.spec.js` | Browser tests: *Add word* and a CSV upload for a word that is in the vocabulary keep its tags, pinyin and other translations, a CSV row over a limit is skipped |
| `e2e/csv-upload.spec.js` | Browser tests: CSV upload dialog — default translation source, per-row `source` column, invalid rows skipped, file larger than 1 MB, a downloaded vocabulary comes back unchanged |
| `e2e/difficult-words.spec.js` | Browser tests: difficult-words drill from the success overlay, an accepted answer on the mix-up screen in the drill keeps the errors of normal answers |
| `e2e/skip-after-wrong.spec.js` | Browser tests: *Skip for today* on the wrong-answer screen after 3 wrong answers in a row on a card; a correct or accepted answer resets the count |
| `e2e/flag-review.spec.js` | Browser tests: *Flag for review* on the result screen shows a flag set before and removes it on a second click |
| `e2e/leech.spec.js` | Browser tests: leech warning on the wrong-answer screen (keep training, back to unseen), no warning after the right word is typed on a homophone or same-meaning screen, leech threshold setting |
| `e2e/new-word-pause.spec.js` | Browser tests: new words paused by the lapsed-words baseline and by a bad session today (accuracy baseline), lapsed baseline setting, the reason on the all-done screen in place of *Introduce new words* (issue #703) |
| `e2e/vocab-lapsed.spec.js` | Browser tests: Vocabulary *Failed last review* chip and reset from the edit sheet |
| `e2e/tag-groups.spec.js` | Browser tests: tag groups (OR in a group, AND between groups) in the Train session sheet and the Vocabulary filter, ⓘ explanation next to every tag field, phone layout |
| `e2e/voice-to-zh.spec.js` | Browser tests: Voice → Chinese card, homophone screen with retype, status row after it, skip with "voice not available" asks the same word in the fallback mode (both voice modes), Settings range row |
| `e2e/answer-buckets.spec.js` | Browser tests: answer and help buckets from pinyin seen/tapped and sound played/pressed, autoplay (and autoplay blocked by blurred pinyin), accept-correct removes the error |
| `e2e/request-guards.spec.js` | Browser tests: one request per double tap (Train, Vocabulary Save, Add prop, demo), newest result wins after fast filter/search changes (Train, Vocabulary, Stats, Pinyin), settings saves kept in order, timeouts with a fake clock (toast, error card, slow-call timeout, registration) |
| `e2e/subject-scope.spec.js` | Browser tests: a late response does not change another word, component or card (word form, component sheet, scene builder, Train breakdowns, answer and added translation), saves are not cancelled and keep their own values (issue #733) |
| `e2e/sentences.spec.js` | Browser tests: Vocabulary → Generate sentences (tag selection, focus words and even coverage, pick and add with a `_s` tag, no-LLM hint, phone layout); LLM endpoint mocked |
| `e2e/texts.spec.js` | Browser tests: Reading page — generate sheet and list states, failed text retry/delete, no-LLM hint and daily limit, reader subtitles (on/off/tap) and word popup, player (skip missing audio, slow speed), phone layout; `/api/texts` mocked |
| `e2e/client-errors.spec.js` | Browser tests: a result screen that fails to draw shows the error and loads the next card; the report dialog offers the last error (message, failed API call or stack) |
| `e2e/training-pool.spec.js` | Browser tests: a word marked as known leaves the difficult-words drill and its counter, a level filter introduces no new word (issue #714) |
| `e2e/session-progress.spec.js` | Browser tests: Train session bar "X of Y today" counts component and mnemonic scene answers; *Accept as correct* counts a word or component card once |
| `e2e/audio-stop.spec.js` | Browser tests: audio that still loads does not play on the next card; a second tap on play while the clip loads plays it only once (issue #620) |
| `e2e/word-audio.spec.js` | Browser tests: a word with a changed text gets the audio of the new text, not the one in the browser cache (issue #736) |
| `e2e/answer-audio.spec.js` | Browser tests: 🔊 button next to a wrong Chinese answer that is not a vocabulary word (`/api/audio/text`), no button for a Latin answer (issue #638) |
| `e2e/submitted-answer.spec.js` | Browser tests: the result screen shows the answer the server checked (`your_answer`), not text typed while the answer is checked (component card, word card, landing-page demo) |
| `e2e/word-is-component.spec.js` | Browser tests: a character that is a word and a component is trained only as the word, the word accepts the component definitions, *More info* shows the component meanings (issue #651), the retype and *Got it* screens accept them (issue #734) |
| `e2e/traditional.spec.js` | Browser tests: traditional form in the Vocabulary list (reference, own word char by char, more than one form), edit in the sheet, reset to library; *Show Traditional Chinese* setting (new-word card, Chinese prompt, result, skip screen, no hint before a to-Chinese answer, Mismatches, disabled without dictionary data); traditional input (on/off), retype with the traditional form of a word that ends in `？`, and the traditional block in the character breakdown |
| `e2e/char-breakdown.spec.js` | Browser tests: the character breakdown shows the pinyin of each character (issue #693) |
| `e2e/gloss-hanzi.spec.js` | Browser tests: a gloss with Chinese characters (`warum (siehe 为什么)`) is not the To-Chinese prompt, and the *Also* line removes its hanzi parts (issue #679) |
| `e2e/mismatches.spec.js` | Browser tests: component-vs-word mismatch detection UI, mismatches page rendering |
| `e2e/credits.spec.js` | Browser tests: landing footer and Settings link to `/credits`, sources with licenses, license text opens, page language |
| `e2e-screenshots/capture.spec.js` | On-demand (`make screenshots-readme`): regenerates the 10 README images in `images/` |
| `e2e-screenshots/landing.spec.js` | On-demand (`make screenshots-landing`): regenerates the landing-page teaser crops in `service/frontend/landing/teasers/` (not the GitHub or terminal ones) |
| `scripts/check-standing-screenshots.sh` | CI check: restyled pages need updated README and landing screenshots |
| `e2e-screenshots/seed.js` | Shared demo data and helpers for both screenshot specs |
| `playwright.screenshots.config.js`, `playwright.landing.config.js` | Configs for the two screenshot specs |
| `playwright.config.js` | Playwright configuration (port 18080, Chromium only, 1 worker) |

### Test helpers
| Path | Purpose |
|---|---|
| `test-helpers/load-frontend.js` | `loadFrontend(files, names, { html, fetch })` — runs the shipped page scripts in one scope for Vitest and returns the named functions and variables, `pendingFetch` |
| `service/sm2/testdata/tier_cases.json` | Cases for Go and Vitest: `ClassifyTier` and `wordTier` |
| `service/sm2/testdata/answer_cases.json` | Cases for Go and Vitest: `NormalizeAnswer`/`ExpandVariants`/`CheckAnswer`/`CheckComponentAnswer` and `normalizeAnswer`/`expandVariants`/`checkAnswer`/`isZhCorrect`/`checkComponentAnswer` |
| `service/handlers/testdata/hanzi_text_cases.json` | Cases for Go and Vitest: `stripHanziParts`, noise glosses, `isSpeakableZh` |
| `service/models/testdata/zh_answer_mode_cases.json` | Cases for Go and Vitest: `IsZhAnswerMode` and `isZhAnswerMode` |
| `service/db/testdata/tag_group_cases.json`, `service/db/testdata/coverage_cases.json` | Cases for Go and Vitest: `tagGroupKey`, component coverage selection |

### Deployment
| Path | Purpose |
|---|---|
| `deploy/nginx.conf` | Sample nginx reverse-proxy config |
| `deploy/vocab-trainer.service` | systemd unit (auto-restarts on binary change via `WatchPaths`) |
| `.github/workflows/test.yml` | CI: runs Go + JS + E2E tests on every push/PR |

## Large files — do not read proactively

| File | Why to skip |
|---|---|
| `dictionary.txt` | 2.5 MB hanzi dataset (not in the repo, only a local copy for `import-hanzi -file`); only needed by `service/cmd/import-hanzi` |
| `cedict_ts.u8` / HanDeDict data file | Large CEDICT-format dictionaries; only needed by `service/cmd/import-cedict` |
| `package-lock.json` | npm lockfile; never needed for code tasks |

## Agent skills

### Issue tracker

Issues live as local markdown files under `.scratch/`. See `docs/agents/issue-tracker.md`.

### Triage labels

Default label vocabulary (needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout — one `CONTEXT.md` + `docs/adr/` at the repo root. See `docs/agents/domain.md`.
