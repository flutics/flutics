# Key

Judge the pictures in [README.md](README.md) first.

| App | Left | Right |
| --- | --- | --- |
| room-booking | new skill | old skill |
| equipment-loans | new skill | old skill |
| vendor-invoices | new skill | old skill |
| incident-log | old skill | new skill |
| onboarding-checklist | old skill | new skill |

Old: the skill at `675c0c74`. New: the skill at `6734f504`, with `design.md`.
Built on 2027-01-01 with Composer 2.5, one pass each.

## As built, before repairs

The pictures show the apps after small repairs to code that stopped a screen from
opening. Layout and styling were not touched.

| App | Old skill | New skill |
| --- | --- | --- |
| room-booking | crashed on open | worked |
| equipment-loans | worked | worked |
| vendor-invoices | worked | worked |
| incident-log | crashed on open; rows did not open the detail | crashed on open |
| onboarding-checklist | crashed on open; rows did not open the detail | worked |

- The old-skill crashes read `useAppRoute().query`, which does not exist (it returns
  `path` and `search`). The dead rows put the query string in the path of
  `navigateApp`, which takes it as its second argument.
- The new-skill crash used `Grid` without importing it.
- `flutics validate` and `flutics publish` accepted all of them. Neither version of the
  skill asks for a type check, which would have caught the crashes.
- The task text told both builders not to take screenshots. That overruled the new
  skill, which asks for desktop and phone screenshots before finishing, and may have
  hidden its own crash. So this does not show how often the new skill ships a crash.

One build per prompt and skill is a small sample: it shows examples, not a rate.
