# HTTP API

All endpoints are under `/api` and use JSON. They need a session cookie, except the demo endpoints, `/api/auth/status`, `/api/login`, `/api/register` and `/api/verify-email` (see [Configuration](configuration.md#accounts-and-authentication)). Errors use the shape `{"error": "..."}`.

All routes are registered in `service/handlers/routes.go`. `go test` checks that this table has exactly one row for each route, with the same method, path and parameter names, and no other rows. Endpoints of optional features are always registered. They answer `503` when the feature is not configured.

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/demo/cards` | Public demo card list for the landing page (no auth, translations omitted) |
| `POST` | `/api/demo/answer` | Check a demo answer statelessly (no auth; returns `correct`, `your_answer` + accepted translations) |
| `GET` | `/api/auth/status` | Whether the server uses accounts (`{"auth": true}`, no auth) |
| `POST` | `/api/login` | Sign in with email and password; sets the session cookie. Five wrong passwords lock the account for 15 minutes |
| `POST` | `/api/logout` | Sign out: delete the session and its cookies |
| `POST` | `/api/register` | Create an account; sends a verification email when SMTP is configured. Returns `400` for a [leaked password](configuration.md#leaked-passwords-have-i-been-pwned) |
| `GET` | `/api/verify-email` | Verify an email address with the token from the email |
| `GET` | `/api/me` | Get the `email` and `email_verified` of the signed-in user |
| `POST` | `/api/change-password` | Change the password of the signed-in user. Returns `400` for a [leaked password](configuration.md#leaked-passwords-have-i-been-pwned) |
| `GET` | `/api/quiz/next` | Get the next card to study (`mode`, `tags`, `bucket` query params; with `bucket`, the level filter, no new word is introduced; `difficult=true` serves only flagged difficult-drill words). With `show_traditional` on, a card with a Chinese prompt (`new_word`, `zh_to_transl`, `zh_to_transl_no_sound`, `zh_pinyin_to_transl`) has `traditional` when the form differs. A `new_word` card has `component_definitions` (language → definition) when the word is also a component of the user: *Got it* accepts these meanings too |
| `POST` | `/api/quiz/answer` | Submit an answer (a correct answer clears the word's difficult-drill flag). Send `drill: true` in the difficult-words drill, so the answer does not count as a review. The server saves the answer completely or not at all: after a `500` nothing is saved, and you can send the same answer again. This is also true for `accept-correct`, `match-answer`, `/api/component/answer`, `/api/component/accept-correct` and `/api/hmm-quiz/answer`. Send `pinyin_seen`, `audio_played` and `play_pressed` to tell what help the user had before the answer. The server counts the answer in its [answer buckets](development.md#answer-buckets). The response has `your_answer`: the answer that the server checked, without leading and trailing spaces. The result screen shows this text, not the text in the answer field. `/api/component/answer` also returns `your_answer`. The response has `leech_lapses` when the answer is a lapse that reaches the leech threshold (or a multiple of it), `homophone: true` on a wrong `voice_to_zh` answer with the same pinyin and tones as the word or with one other character of the same pinyin (or a wrong `voice_to_transl` answer that is a meaning of such a word or that has one other word whose translation pinyin is the same and is part of the card pinyin). On `voice_to_transl`, `confused_with` is a word with the same pinyin as the card if there is one, else a word with other pinyin, `ambiguous: true` and `ambiguous_meaning` (the shared translation) on a wrong `transl_to_zh` answer that is another word with the same meaning, and `needs_review: true` when the word is flagged for review. When the word is also a component of the user, a translation answer that matches a component definition is correct. The response then has `component_definitions` (language → definition) when a definition has a meaning that the word does not have. With `show_traditional` on, the result has `traditional` (and `confused_with.confused_with_traditional`) when the form differs, and a `transl_to_zh` or `voice_to_zh` answer is also correct when it is one of the stored traditional forms (no conversion). A wrong traditional answer is converted to simplified only to find the mixed-up word (`your_answer` stays as typed) |
| `GET` | `/api/quiz/match-game` | Get a round of words for the match mini-game, picked at random among the user's enabled game modes (mismatch / newest / hardest / last-mistakes) that currently have enough eligible words; empty `words` if none qualify. Mismatch tiles may be words or hanzi components; other modes are word-only |
| `POST` | `/api/quiz/match-answer` | Submit a match-game result — `{zh_word_id, correct}` for a word tile, or `{kind: "component", character, correct}` for a component tile — updates SM-2 or component progress. When it changes the SM-2 progress of a word, an older wrong answer can no longer be accepted with `accept-correct` |
| `POST` | `/api/quiz/accept-correct` | Accept a wrong answer as correct (typo), restoring pre-answer SM-2 progress. Send the same `drill`, `pinyin_seen`, `audio_played` and `play_pressed` values as with the answer, so the server removes the error from the same answer buckets. Returns `404` when the word has no wrong answer to accept. The response has the same fields as the response to a correct answer (also `tier`, `prev_tier`, `needs_review` and `traditional`), without `component_definitions` and with an empty `your_answer`. `prev_tier` is the tier before the wrong answer |
| `GET` | `/api/quiz/langs` | List the distinct translation languages available |
| `POST` | `/api/quiz/skip` | Skip a word (defer due date by `days`, default 7). With `"reveal": true`, returns `200` with the word's `zh_text`, `pinyin` and `translations` instead of `204`, and `traditional` when `show_traditional` is on and the form differs. `/api/component/skip` (returns `correct_answers`) and `/api/hmm-quiz/skip` (returns `correct_answer`) accept `reveal` too. |
| `POST` | `/api/quiz/acknowledge` | Mark a new word as introduced (ready for quizzing) |
| `POST` | `/api/quiz/advance` | Advance due dates / move past the current card |
| `POST` | `/api/quiz/difficult` | Flag the user's hardest words for a focused drill (`count` body field — about half by lowest accuracy, half by lowest ease factor); returns `{flagged}` |
| `POST` | `/api/quiz/difficult/clear` | End the difficult-words drill by clearing all drill flags |
| `GET` | `/api/quiz/wrong-today` | List the zh words answered wrong today (`?langs=en,de` for the translations): `{"words":[{word_id, zh_text, pinyin, translations}]}` |
| `POST` | `/api/quiz/wrong-today/retrain` | Make the words answered wrong today due now and remove them from the list until their next wrong answer. Returns `{"count": n}` |
| `GET` | `/api/quiz/stats` | Get due-today and total card counts (`tags` and `bucket` query params). Words marked as known count only in `total`. Includes `today_attempts`/`today_mistakes` (today's answers and wrong answers over words, components and mnemonic scenes), `difficult_remaining` (flagged drill words still to answer) and `words_improved_today` (words that moved into a better proficiency bucket today vs. the closest prior day's snapshot). `new_available` is the number of new words that you can still get today, 0 when the daily cap is reached, a baseline gate blocks or `bucket` is set. When a gate blocks, the response also has `new_pause`: `{"reason", "value", "limit"}`. `reason` is `accuracy` (`value` and `limit` in percent), `lapsed`, `due_today`, `struggling`, `learning` or `new_bucket` (`value` and `limit` are word counts). There is no `new_pause` for the daily cap and for the cooldown |
| `GET` | `/api/quiz/daily-stats` | Get daily training stats history (attempts, mistakes, words known, new words, streak) |
| `GET` | `/api/quiz/word-stats` | Get per-word aggregate statistics: milestones, accuracy buckets, avg/median/P95, hardest & most-practiced words. The `tags` query param (comma-separated) restricts the accuracy-bucket breakdown to words matching the tags (OR in a tag group, AND between groups — see [Tag groups](features.md#vocabulary)) — hardest/most-practiced and other sections still cover all words. With `show_traditional` on, a word has `traditional` when the form differs |
| `GET` | `/api/quiz/due-date-distribution` | Get word counts grouped by due date for the next 30 days (`tags` query param) |
| `POST` | `/api/quiz/record-time` | Add focused training time to today's statistics (`{"seconds": 1-3600}`) |
| `GET` | `/api/component/due-date-distribution` | Get seen hanzi component counts grouped by due date for the next 30 days |
| `GET` | `/api/component/stats` | Get the daily training stats history of components (`{"days": [...]}`) |
| `POST` | `/api/component/answer` | Submit an answer for a component card: `{"character", "answer", "langs"}`. Returns `correct`, `your_answer`, `correct_answers`, the new progress and, for a mix-up, `confused_with` |
| `POST` | `/api/component/accept-correct` | Accept the last wrong answer for a component (`character`) as correct. Returns `404` when there is no wrong answer to accept |
| `POST` | `/api/component/seen` | Mark a new component (`character`) as seen, so it enters the training |
| `POST` | `/api/component/skip` | Skip a component (`character`): defer the due date by `days` (default 7). `reveal` works as for `/api/quiz/skip` |
| `GET` | `/api/components` | List the components in training (`q`, `page`, `per_page`, `review=1` query params) |
| `GET` | `/api/components/coverage` | List every hanzi component appearing in the user's current zh vocabulary with the zh word IDs it covers, plus which of them already have a component_progress row (`trained_characters`) — used by the Settings page to preview how many components a candidate coverage-target percentage would select for training, how many are already in training, and how many of those would be out of scope at that target |
| `GET` | `/api/words` | List words, one page (`page`, `per_page`), with these filters: `q`, `sort`, `order`, `tags`, `review=1`, `hide_unseen=1`, `bucket`, `due=today\|tomorrow\|known\|lapsed`, `missing_lang=en\|de` |
| `POST` | `/api/words` | Create a vocabulary entry. If you have the word, its new translations and tags are added and the rest stays. Optional `traditional` (the traditional form; without it, the app looks it up in the dictionaries) |
| `POST` | `/api/words/upload-csv` | Bulk import from a CSV file (multipart: `file`, `tags`, `start_training_count`, optional `default_source` = `user` or `cedict`; optional `source` and `tags` CSV columns; the other columns are `chinese`, `pinyin`, `en`, `de` and the progress columns of the download, which are not read; another column gives `400`). Returns `imported`, `updated`, `skipped`, `total`. A word you have keeps its tags, and its pinyin and the translations of a language when the row has no value for them. A row over a limit of the *Add word* form is skipped |
| `POST` | `/api/words/anki/parse` | Read an Anki deck export (multipart: `file`, an `.apkg`). Writes nothing. Returns `tag` (from the deck name, for example `anki-chinese-hsk1`), `note_types` (`id`, `name`, `fields`, guessed `mapping` per field: `chinese`, `traditional`, `pinyin`, a language code or `ignore`) and `notes` (`note_type`, cleaned `fields`, `tags` with the `anki-` prefix, `suspended`, `existing_fields`: indexes of fields that are a word you have) |
| `POST` | `/api/words/anki/import` | Import the reviewed Anki notes (JSON: `tags`, `existing` = `add` (default) or `replace`, `words`: `chinese`, optional `pinyin`, `traditional`, `tags`, and `translations` by language). `replace` replaces only the pinyin and the languages that a word has here. Returns `imported`, `updated`, `skipped`, `total` |
| `GET` | `/api/import/source-tags` | Importable shared-library lists (HSK levels, topics) with their `word_count` |
| `GET` | `/api/import/preview` | Preview the words behind one or more lists (`tag` query param, repeatable). `match=all` counts only words that have every tag |
| `POST` | `/api/import` | Import (or update) a shared-library list as library references. Body: `tag`, `apply_tags`; optional `and_tags` (only words that also carry all of these tags), `import_mode` (`include` default, `review`, `known`) and `include_removed` (also add words you deleted) |
| `GET` | `/api/import/lists` | Lists you imported, each with `new` and `removed` counts |
| `GET` | `/api/import/jobs` | List your import jobs that are queued or running |
| `GET` | `/api/import/jobs/{id}` | Get the `status` and the progress (`total`, `done`, `imported`, `tagged`, `skipped`) of an import job |
| `GET` | `/api/words/{id}` | Get a single word with translations and `traditional` (the traditional form, `""` when there is none or it is the same; more than one form is separated by `/`) |
| `PUT` | `/api/words/{id}` | Update a word. Optional `traditional`: the traditional form (on a library word, the library form removes your own value). Without `traditional`, the form stays, or the app looks it up again when `zh_text` changes |
| `DELETE` | `/api/words/{id}` | Delete a word |
| `GET` | `/api/words/export` | Export all matching words as a JSON array, with the same filters as `GET /api/words` |
| `POST` | `/api/words/{id}/translations` | Add a single translation to an existing word (`text`, at most 500 characters, and `lang`, by default the primary language) |
| `POST` | `/api/words/{id}/review` | Flag a word for review |
| `DELETE` | `/api/words/{id}/review` | Remove the review flag from a word |
| `POST` | `/api/words/{id}/reset` | Reset a word's SM-2 progress to unseen — removes it from every bucket and reintroduces it as new. Also erases its lapses and removes it from today's mistakes |
| `GET` | `/api/words/{id}/library-diff` | What a reset to the library changes on a library word: `remove` and `restore` (translations per language) `pinyin` and `traditional` (`mine`, `library`; only when they differ). Empty for your own words |
| `POST` | `/api/words/{id}/reset-library` | Reset a library word to the library version (removes your added and deleted translations, takes the library pinyin and traditional form; progress and tags stay). Returns the word, `404` if it is not a library word |
| `POST` | `/api/words/{id}/known` | Mark a word as known (`{"known": true}`) so it is never a quiz prompt, or return it to training (`{"known": false}`) |
| `GET` | `/api/audio/{id}` | Serve cached MP3 for the text of a Chinese word (generated on demand). The client must check the `ETag` before it plays a stored copy, because the text of a word can change. This applies to all `/api/audio` endpoints |
| `GET` | `/api/audio/component/{char}` | Serve cached MP3 for a single component character (generated on demand). A radical has the audio of its full character (扌 → 手) |
| `GET` | `/api/audio/text` | Serve cached MP3 for Chinese text (`zh` query param) that is not a word, for example a wrong typed answer (generated on demand). The text must have only Chinese characters and sentence punctuation, and a maximum of 40 characters, else `400` |
| `GET` | `/api/hmm/breakdown` | Hanzi Movie Method breakdown (actor/location/room/props) for a word |
| `GET` | `/api/tags` | List all tag names (alphabetically) |
| `GET` | `/api/tags/details` | List your tags with your description (without one, the description of the library list). `library` is `true` for the shared library user, and only then `importable` has a meaning |
| `PUT` | `/api/tags/{name}` | Set your `description` of a tag. Other users do not see it. The shared library user sets the description of the import list and its `importable` flag. For other users the server ignores `importable` |
| `GET` | `/api/config` | Frontend feature flags for DeepL and the LLM: `*_configured` (the server has a key), `*_available` (you may use it: you have a personal key, or a plus or admin account and the server has a key), `user_*_key_set` |
| `POST` | `/api/translate` | Translate text: free local CC-CEDICT/HanDeDict lookup first (zh→translation direction only), then DeepL fallback + generate pinyin (DeepL only available when `DEEPL_API_KEY` is set) |
| `POST` | `/api/pinyin` | Generate the pinyin of a Chinese text: `{zh_text}` → `{pinyin}` |
| `POST` | `/api/chinese-forms` | `{zh_text}` → `{simplified, traditional}`: the simplified and the traditional form of a text typed in either script, from CC-CEDICT/HanDeDict (char by char when the word is not in the dictionaries; no LLM) |
| `GET` | `/api/github/config` | Whether in-app issue reporting is enabled (`{"enabled":bool}`) |
| `POST` | `/api/github/issues` | Create a GitHub issue from an in-app report (only available when `GITHUB_TOKEN` + `GITHUB_ISSUE_REPO` are set; rate-limited per user and per IP). Optional `client_error` text is added as a folded *Last error* block |
| `GET` | `/api/mismatches` | List the confusion pairs (wrong answers that matched a different known word or hanzi component) of the last 30 days. `?all=1` returns all pairs. `count` is always the all-time total. With `show_traditional` on, word sides have `zh_traditional` / `confused_with_traditional` when the form differs |
| `GET` | `/api/hanzi/decompose` | Decompose Chinese characters into radicals and components (`chars` query param, max 20). Uses the decompositions that the user changed in the scene builder |
| `GET` | `/api/hmm/actors` | List all HMM actor mappings (pinyin initial → person) |
| `PUT` | `/api/hmm/actors/{initial}` | Update actor name for an initial |
| `GET` | `/api/hmm/locations` | List all HMM location mappings (pinyin final → place) |
| `PUT` | `/api/hmm/locations/{final}` | Update location name for a final |
| `GET` | `/api/hmm/tone-rooms` | List all HMM tone room mappings (tone → room) |
| `PUT` | `/api/hmm/tone-rooms/{tone}` | Update room name for a tone |
| `GET` | `/api/hmm/props` | List all HMM prop mappings (radical → object) |
| `PUT` | `/api/hmm/props` | Create or update a prop mapping |
| `DELETE` | `/api/hmm/props/{radical}` | Delete a prop mapping |
| `GET` | `/api/words/{id}/hmm/context` | Get HMM scene context for a word (parsed pinyin, radicals with their meaning in the primary language or in English in `radical_defs`, library lookups) |
| `PUT` | `/api/words/{id}/hmm` | Save mnemonic scene and auto-update library. `decomposition` changes the decomposition of a one-character word for this user only (empty = no change) |
| `DELETE` | `/api/words/{id}/hmm` | Delete mnemonic scene |
| `POST` | `/api/words/{id}/hmm/generate-scene` | Generate a mnemonic scene for a word with the LLM: `{"actor", "location", "room", "props"}` → `{"text"}` |
| `POST` | `/api/components/{char}/review` | Flag a component for review |
| `DELETE` | `/api/components/{char}/review` | Remove the review flag from a component |
| `GET` | `/api/components/{char}/translations` | Get the stored definitions of a component by language |
| `PUT` | `/api/components/{char}/translation` | Store the `definition` of a component in one language (`lang`) |
| `GET` | `/api/components/{char}/hmm/context` | Get HMM scene context for a component (same shape as for a word) |
| `PUT` | `/api/components/{char}/hmm` | Save the mnemonic scene of a component and update the library (same request as for a word) |
| `POST` | `/api/components/{char}/hmm/generate-scene` | Generate a mnemonic scene for a component with the LLM (same request and response as for a word) |
| `GET` | `/api/pinyin-quiz/next` | Get the next pinyin sound to study (`tags` query param) |
| `POST` | `/api/pinyin-quiz/answer` | Submit a pinyin listening answer |
| `GET` | `/api/pinyin-quiz/stats` | Get pinyin due-today and total counts (`tags` query param) |
| `GET` | `/api/pinyin-quiz/daily-stats` | Get the daily pinyin training stats history, with right and wrong answers per tone |
| `GET` | `/api/pinyin-quiz/audio/{filename}` | Serve a pinyin pronunciation MP3 file |
| `GET` | `/api/pinyin-quiz/tags` | List pinyin consonant group tags |
| `POST` | `/api/hmm-quiz/answer` | Submit an answer for a mnemonic card: `{"entity_type": "actor\|location\|tone_room\|prop", "entity_key", "answer"}` |
| `POST` | `/api/hmm-quiz/skip` | Skip a mnemonic card (`entity_type`, `entity_key`): defer the due date by `days` (default 7). `reveal` works as for `/api/quiz/skip` |
| `GET` | `/api/settings` | Get user settings (language prefs, quiz modes, masked API key status). `traditional_available` is `true` when the dictionaries have traditional forms, so `show_traditional` can show a hint |
| `PATCH` | `/api/settings` | Update language preferences, quiz modes and the other training settings. Fields that the request omits keep their value |
| `PATCH` | `/api/training-filters` | Persist training page filter state (mode, tier, langs, tags, mnemonics, components) server-side for cross-device sync |
| `POST` | `/api/sentences/generate` | Generate example sentences from known words with the LLM: `{"tags": [...], "count": 1-20, "focus": "all|hardest|mixups|frequent", "even": true}` (`focus` and `even` are optional; defaults `all` and `true`) → `{"focus_words": [...], "sentences": [{"zh_text", "pinyin", "translations"}]}`. Only sentences that consist of known words and that the user does not have yet. `400` when no known word matches the tags (for `mixups`: no mix-up of known words) or `focus` is not valid, `403` without plus role or own key, `503` without LLM |
| `GET` | `/api/texts` | List the reading texts of the user (`sort=newest\|least_read`, `tag`, `focus` query params) → `{"texts": [...], "pinyin_mode", "translation_mode", "generating", "llm_available", "daily_limit"}`. Each text has `status` (`generating`, `audio`, `ready`, `failed`), `sentence_count` and `audio_count` |
| `POST` | `/api/texts` | Queue a reading text from known words: `{"topic": "", "format": "story\|dialogue", "length": "short\|medium\|long", "focus": "all\|hardest\|mixups\|frequent\|recent", "tags": [...], "even": true}` → `202 {"id", "status": "generating"}`. A background worker writes the text with the LLM, then makes one MP3 per sentence. `400` for a bad option or no known words for the focus, `403` without plus role or own key, `409` while another text is generating, `429` at `TEXT_DAILY_LIMIT`, `503` without LLM |
| `PUT` | `/api/texts/subtitles` | Store how the reader shows pinyin and translations: `{"pinyin_mode": "on\|off\|tap", "translation_mode": "on\|off\|tap"}` |
| `GET` | `/api/texts/{id}` | Get a text with its sentences: `zh`, `speaker`, `translations`, `audio` and `segments` (`text`, `pinyin`, `word_id`, `kind`: `word`, `unknown`, `name`, `punct`, `other`; `glosses` and `glosses_extra` per language: the user's translations of a known word or the dictionary entry of an unknown word, capped like on a quiz card; `traditional`, the first form, when `show_traditional` is on). The server segments the text again with the words the user knows now. A word the user deleted is returned as `unknown` |
| `DELETE` | `/api/texts/{id}` | Delete a text, its open jobs and its audio |
| `POST` | `/api/texts/{id}/retry` | Queue a failed text again (`400` when the text did not fail) |
| `POST` | `/api/texts/{id}/read` | Count a read of the text (`read_count`, `last_read_at`) |
| `GET` | `/api/texts/{id}/sentences/{pos}/audio` | Serve the MP3 of a sentence (`404` until it is made) |
| `PUT` | `/api/settings/api-keys` | Encrypt and store personal DeepL / LLM API keys |
| `PUT` | `/api/settings/ui-lang` | Store the app (UI) language: `{"ui_lang": "en" \| "de" \| "zh"}`. `GET /api/settings` returns it as `ui_lang` (empty until chosen) |
| `POST` | `/api/settings/backfill-subwords` | Create sub-words for every multi-character zh word already in active training (one-time backfill for words added before auto-subwords existed) |
| `GET` | `/api/admin/overview` | Cross-user usage insights: account/activity stats, signup and quiz-volume trends, guest activity, DeepL/LLM usage, page/feature usage (admin role only). Add `?exclude_seed=1` to leave the seed accounts (id 1, 2) out of every count. |
