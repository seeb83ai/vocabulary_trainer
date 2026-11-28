# Traditional input and breakdown

Status: needs-triage
Type: AFK

## Parent

`.scratch/traditional-chinese/PRD.md`

## What to build

When "Show Traditional Chinese" is on, a learner can type a traditional answer in the
→ Chinese modes. The server converts each typed traditional char to simplified, then runs
the normal answer check. *More info* also shows a display-only breakdown of the
traditional chars that differ.

## Acceptance criteria

- [ ] A trad → simp char map from the single-char dictionary entries. A char with no
      entry stays as typed.
- [ ] Setting on: `transl_to_zh` and `voice_to_zh` answers are converted before the
      check. 說話 and the mix 說话 are correct for 说话.
- [ ] Setting off: no conversion. 說話 is wrong, as today.
- [ ] Confusion detection, the homophone screen and the pinyin of a wrong answer use the
      converted text.
- [ ] The result screen shows the text the learner typed (`your_answer`).
- [ ] *More info*: a "Traditional" block with the breakdown of each char that differs
      (这是 → only 這). More than one form: all breakdowns. No data for a char: only the
      char.
- [ ] Traditional components get no "new component" badge, no component cards and no
      confusion rows.
- [ ] `docs/features.md` updated.
- [ ] Go tests: conversion map, answer check with setting on/off, mixed input, no
      component side effects. E2E test: typed traditional answer is correct with the
      setting on and wrong with it off. *More info* shows the block. PR screenshots
      captured.

## Blocked by

- `.scratch/traditional-chinese/issues/02-show-traditional-hint.md`
