# Traditional form per word (data + Vocabulary)

Status: needs-triage
Type: AFK

## Parent

`.scratch/traditional-chinese/PRD.md`

## What to build

Each zh word gets a traditional form. `import-cedict` keeps the traditional column of the
dictionary. The library refresh fills the traditional form of library words and of own
words. A library reference reads the form of its library word. The learner can edit the
form in the Edit sheet (stored as an override) and "Reset to library" clears it. The
Vocabulary list shows the form small, below the simplified text, only when it differs.

## Acceptance criteria

- [ ] Migration adds `cedict_entries.traditional` and `words.traditional` (nullable,
      idempotent guards).
- [ ] `import-cedict` stores the traditional column for EN and DE. The `-append` mode
      works too.
- [ ] The library refresh fills `traditional` on library words from the word-level
      dictionary entry. More than one form is stored as all forms (for example `乾/幹`).
- [ ] With no word-level entry, the form is built char by char from single-char entries,
      only when each char has one traditional form. Else it stays empty.
- [ ] The refresh fills an empty `traditional` on own words. It never overwrites an
      edited value.
- [ ] A library reference with no override returns the form of its library word. An edit
      stores an override. "Reset to library" clears it, and the reset diff lists it.
- [ ] The word API (list, get, create, update) returns and accepts `traditional`.
- [ ] Vocabulary list shows the form small, only when it differs from the simplified
      text. The Edit sheet has an editable field.
- [ ] ADR-0005 has an amendment: the traditional form is shared with an override, like
      glosses.
- [ ] `docs/self-hosting.md` says: re-run `import-cedict` once after the upgrade.
      `docs/data-import.md`, `docs/api.md` and `docs/features.md` updated.
- [ ] Go tests: migration, import parsing, refresh fill, char-by-char rule, reference
      inherit/override/reset, handler round trip.
- [ ] E2E test (`e2e/traditional.spec.js`): the Vocabulary list shows the form, the Edit
      sheet edits it. PR screenshots captured.

## Blocked by

None - can start immediately
