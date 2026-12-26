# CONTEXT.md — Vocabulary Trainer

## Purpose

A shared, hosted web application for learning Chinese vocabulary using spaced repetition. Users sign up with an email address and study Chinese lexical units paired with translations in their native language. Chinese is always the target language being learned; the native-language side (English, German, or others) is always the prompt or answer reference.

## Core domain terms

**Vocabulary entry**
Any Chinese lexical unit — a single character, a multi-character word, a phrase, an idiom, or a full sentence — paired with one or more translations in a native language. The canonical unit in the system. Never call it just "word" when precision matters; a vocabulary entry may span multiple characters or words.

**Native language**
The non-Chinese side of a vocabulary entry. Currently English (EN) and German (DE); designed to support additional languages. Each user configures a primary native language and an optional secondary language. The system always presents Chinese as the quiz target.

**SM-2 progress**
Per-user, per-entry scheduling state that drives spaced repetition. Governs the next due date, ease factor, and repetition interval for each entry. Based on the SM-2 algorithm with fixed calibrated parameters (`QualityCorrect = 4`, `QualityWrong = 0`) — these values must not be adjusted speculatively.

**Training pool**
The zh vocabulary entries of a user that training may use: not marked as known, and matching the tag and tier filters. Every query that serves a word card or counts due, new or drill words uses the same pool (`wordPool` in `service/db/training_pool.go`), so the cards and the counts agree. An unseen entry has no tier, so a tier filter excludes it. Entries marked as known stay outside the pool, but they still count in the vocabulary list, the total word count and the mix-up detection.

**Learning phase**
The initial drill period for a newly introduced vocabulary entry. Cards in the learning phase appear at short retry intervals (minutes, not days). A card graduates from the learning phase after 3 correct answers in a row; wrong answers reset the streak. Tracked by the `learning_new_word` flag on `sm2_progress`.

**Component**
A hanzi radical or sub-character part shown during vocabulary entry introduction as a memory aid. Components help users memorise characters by breaking them into recognisable parts. Components have their own SM-2 progress (`component_progress`) and their own quiz cards. A character that is also a zh vocabulary entry of the user is trained only as the vocabulary entry: the component quiz skips it, and the entry accepts the component definitions as answers.

**Tag**
A user-defined organisational label (e.g. `HSK1`, `food`, `travel`) attached to vocabulary entries. Tags filter which entries appear in training and on the vocabulary list. Tags are purely organisational — they never affect SM-2 scheduling parameters or quiz difficulty.

**Quiz mode**
The direction and format of a single review card, or the rule that picks it. "Translation" is the native-language side.

Fixed directions:
- **Translation → ZH** (`transl_to_zh`)
- **ZH → Translation** (`zh_to_transl`), also without sound (`zh_to_transl_no_sound`)
- **ZH + Pinyin → Translation** (`zh_pinyin_to_transl`)
- **Voice → Translation** (`voice_to_transl`) — only the audio plays
- **Voice → ZH** (`voice_to_zh`) — only the audio plays, the answer is hanzi

Modes that pick a direction for each card:
- **Random** — any direction that the settings allow for the tier of the entry
- **Progressive** — by the tier of the entry
- **Cycle** — the next step of a sequence from the settings

A card in the learning phase follows its own three steps from the settings, whatever mode is selected.

**Daily new-word cap**
A per-user limit on how many brand-new vocabulary entries are introduced per day (UTC). Each user sets it in the settings. `MAX_NEW_WORDS` (default: 5) is only the start value for new accounts. Once the cap is reached, only previously-seen cards are served for the rest of the day, unless the user resets the cap. Prevents cognitive overload. Other gates can also pause new entries, see `docs/scheduling.md`.

**Pinyin training**
A separate learning mode for tone and sound discrimination. Users hear a pinyin syllable and identify it. Tracked by its own SM-2 progress table (`pinyin_progress`), independent of vocabulary entry progress.

**Mnemonic (HMM)**
A Hanzi Movie Method scene linking a character to an actor (pinyin initial), location (pinyin final), room (tone), and prop (radical). A user builds their personal mnemonic library of actors, locations, rooms and props at `/mnemonics`. Scenes are memory aids: they appear during training to support recall and are not quizzed. The named library entries are quizzed with their own cards (for example initial → actor) and have their own SM-2 progress (`hmm_progress`).

**Answer bucket**
The help a user had on a quiz card before the answer: hanzi only (`zh_only`), pinyin seen (`pinyin`), sound played with the hanzi visible (`voice`), sound only (`voice_only`), or the translation → Chinese direction (`to_zh`). An answer with pinyin and sound counts in both buckets. Help buckets (`pinyin_reveal_offered`, `pinyin_revealed`, `play_offered`, `play_pressed`) count the cards where the user could reveal a blurred pinyin hint or press play, and the cards where they did. The app counts attempts and errors per word and bucket, per day (kept 30 days) and per month (kept), to find a user's weaknesses. Drill answers do not count.

**Confusion pair**
A recorded instance where a user's wrong answer is a valid translation of a *different* known vocabulary entry. Tracked to surface systematic mix-ups. Visible on `/mismatches`.

**Reading text**
A short Chinese story or dialogue the LLM writes from a learner's known vocabulary entries, stored for reuse on `/texts`. A text is not a vocabulary entry: it never enters SM-2 progress or training. Its sentences are split into segments (known word, unknown word, name, punctuation). Each sentence gets its own MP3, made by a throttled background queue.

**Library**
The shared set of zh vocabulary entries, list tags and glosses owned by the library user (user 1), built from CC-CEDICT and HanDeDict. Read-only in the UI. See ADR-0005.

**Library reference**
A learner's own zh word row that points to a library entry (`library_word_id`). It has no copied glosses; the learner sees the library glosses in their native languages, adjusted by their translation overrides. Progress, tags and mnemonics hang off it like off any own entry.

**Translation override**
A learner's change to the glosses of a library reference: an added gloss (an own link on the reference) or a deleted library gloss. Private to the learner. Library updates do not remove it; "reset to library" does.

**Tombstone**
A record that a learner deleted a library reference, so that a list sync does not add the entry again.

## Architecture invariants

- Chinese (`language = 'zh'`) is the fixed pivot language. Every vocabulary quiz card belongs to a zh vocabulary entry. Pinyin training, character components, and mnemonics are Chinese-specific features and will not be generalised to other languages.
- The SM-2 progress of vocabulary is always tracked on the zh vocabulary entry. Components, pinyin sounds and mnemonic library entries have their own progress tables. `word_id` in quiz responses always refers to the zh entry, never a translation.
- `GetNextCard` must always filter `WHERE w.language = 'zh'`.

## What this app is not

- Not a general-purpose language learning platform — Chinese is a hard constraint, not a configuration option.
- Not a competitive game. There are no points, leaderboards or rewards. The app shows a day streak and has an optional match game, and both only support the daily reviews.
- Not an SRS research tool — SM-2 parameters are frozen; the app is optimised for practical daily use, not algorithm experimentation.
