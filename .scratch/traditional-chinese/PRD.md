# PRD: Traditional Chinese hint

Status: needs-triage

## Problem Statement

The app shows simplified Chinese only. `import-cedict` discards the traditional column of
CC-CEDICT and HanDeDict. A learner who also wants to read traditional characters (signs
and menus in Taiwan or Hong Kong, older books) cannot see the traditional form of a word.
A learner who types a traditional answer (說 for 说) gets "wrong".

## Solution

Simplified Chinese stays the main script. A new user setting **"Show Traditional Chinese"**
(default off) adds the traditional form as a second, smaller hint where a learner reads a
word. When the setting is on, traditional input is also accepted in the → Chinese modes.

The data is mainland vocabulary (HSK, CC-CEDICT). The feature shows that vocabulary in
traditional characters. It does not teach Taiwan Mandarin (other words, other
pronunciations, zhuyin).

## Decisions

1. **Data source.** `import-cedict` keeps the traditional column
   (`cedict_entries.traditional`). A new column `words.traditional` holds the form of a
   word. The library refresh fills it.
2. **More than one form.** Mostly single characters (干 → 乾/幹, 发 → 發/髮). Show all
   forms ("乾 / 幹").
3. **No dictionary match** (own words, CSV, sentence cards): convert char by char from
   single-char dictionary entries, only when each char has one traditional form. Else no
   hint.
4. **Library references inherit.** A reference keeps `traditional` empty and reads the
   value of its library word. An edit in the Edit sheet stores an override. "Reset to
   library" clears the override. This amends ADR-0005 (until now only glosses are shared).
5. **Own words.** The library refresh fills an empty `traditional` on own words. It never
   overwrites a value the learner edited.
6. **Before the re-import.** If `cedict_entries` has no traditional data, the setting is
   disabled with a note that the admin must update the dictionary.
7. **Where the hint shows.** Train card with a Chinese prompt (not before the answer in the
   → Chinese and voice modes), result screen and *More info*, Vocabulary list and Edit
   sheet, Mismatches page, Stats word table. Not in: match game, Components tab,
   Mnemonics, Pinyin page, generated sentences, landing-page demo.
8. **Input.** Only when the setting is on: the server converts each typed traditional char
   to simplified before the normal answer check. Mixed input (說话) is accepted. Confusion
   detection, the homophone screen and the pinyin of a wrong answer work on the converted
   text. The result screen shows the text the learner typed (`your_answer`).
9. **Breakdown.** *More info* shows a display-only "Traditional" block for the chars that
   differ. The data is already in `hanzi_decompositions` (Make Me a Hanzi has both
   scripts). These components get no "new component" badge, no component cards and no
   confusion detection.

## Out of scope

- A traditional-first mode (traditional as the main script).
- Traditional component training and mnemonics.
- The Chinese UI language in traditional.
- Traditional forms for LLM-generated sentences.

## Rollout

1. Merge slice 01. Migrations add the empty columns.
2. The admin re-runs `import-cedict` for EN and DE. Its library refresh fills
   `traditional` on library words and on own words.
3. Merge slices 02 and 03.

## Slices

1. `issues/01-traditional-form-per-word.md`
2. `issues/02-show-traditional-hint.md`
3. `issues/03-traditional-input-and-breakdown.md`
