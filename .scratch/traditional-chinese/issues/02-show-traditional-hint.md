# "Show Traditional Chinese" hint in training

Status: needs-triage
Type: AFK

## Parent

`.scratch/traditional-chinese/PRD.md`

## What to build

A new user setting "Show Traditional Chinese" (default off). When it is on, the
traditional form shows as a small hint below the simplified text, only when it differs:
on the Train card with a Chinese prompt, on the result screen and in *More info*, on the
Mismatches page and in the Stats word table. In the → Chinese and voice modes, the hint
shows only on the result screen, never before the answer.

If the dictionary has no traditional data yet, the setting is disabled and a note tells
the learner that the admin must update the dictionary.

## Acceptance criteria

- [ ] Migration adds the user setting (default off). The settings API reads and writes it.
- [ ] The settings API reports if traditional dictionary data exists. Settings shows the
      toggle disabled with a note when it does not.
- [ ] Card and answer responses include the traditional form when the setting is on.
- [ ] Train card: hint below the Chinese prompt. No hint before the answer in
      `transl_to_zh`, `voice_to_zh`, `voice_to_transl` and `mask_pinyin` cards.
- [ ] Result screen and *More info*: hint below the hanzi.
- [ ] Mismatches page and Stats word table: small hint.
- [ ] No hint in the match game, Components tab, Mnemonics, Pinyin page, sentences tab,
      landing-page demo.
- [ ] Setting off: no visible change anywhere.
- [ ] `docs/features.md` and `docs/api.md` updated.
- [ ] Go handler tests for the new fields and the setting. E2E test: setting on/off on
      the Train card and result screen, disabled toggle without data. PR screenshots
      captured.

## Blocked by

- `.scratch/traditional-chinese/issues/01-traditional-form-per-word.md`
