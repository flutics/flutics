# Homework sample product

Rebuild plan and UI spec: [homework-design.md](homework-design.md).

Two apps demonstrate capability links, anonymous audio uploads, and a mobile-first student experience.

| App | Slug | Audience |
|-----|------|----------|
| Teacher console | `homework-teacher` | Internal (Acme Sales) |
| Student form | `homework` | Public (`access.public: true`) |

## Data model

All tables live in **homework-teacher**:

- `assignments` — title, instructions (markdown), due date, `grades_released`, `owner_id` (signed-in teacher)
- `questions` — ordered `text` or `audio` prompts, optional audio prompt file, `audio_limit_sec`, `max_attempts`
- `student_links` — per-student `token_hash` (SHA-256 hex of the URL token), optional expiry, revoke
- `submissions` — status (`not_started` → `submitted` → `graded`), total score
- `answers` — text and/or `file` audio id, per-question score and feedback

The public **homework** app imports protected exports and actions from **homework-teacher** (`student_assignment_v2`, `student_questions_v1`, `student_*` actions).

## Security

- Students open `/p/<workspace>/homework/t/<token>` (or `?t=<token>`). The shell passes the token when minting the app JWT.
- RLS uses `meadow_rt.link_token_hash()` (set from the token in the API layer). Only the **hash** is stored in `student_links.token_hash`. Export views join `assignments`, so `assignments` select policy must allow rows for a valid link token (same pattern as `questions`).
- Anonymous queries/actions require `allow_anonymous: true` on the operation and table.
- Audio uploads use manifest `file` arguments (`mime_types`, `max_bytes`) and `POST /api/v1/rt/apps/{id}/uploads`. Playback uses short-lived signed URLs (`POST …/files/{id}/url`).
- Wrong, expired, or revoked tokens see no assignment rows.

## Publish and enable public access

```bash
meadow publish examples/homework-teacher
meadow publish examples/homework
```

In the shell: open **homework** → Audience → **Public** and enable **Public access**.

Teacher app: create an assignment, add questions, add students (generates links). Share `/p/acme-sales/homework/t/<token>`.

## Local seed

After `scripts/dev-reset.sh`, Acme Sales includes a demo assignment **Photosynthesis check-in** for **Student A**. Student link token (path segment):

`demo-seed-student-link-token-0001`

Full URL (local): `http://localhost:8080/p/acme-sales/homework/t/demo-seed-student-link-token-0001`
