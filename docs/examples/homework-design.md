# Homework sample — design & rebuild plan

This document is the step-by-step plan for the **homework-teacher** (internal) and **homework** (public capability-link) example apps. Overview and security notes live in [homework.md](homework.md).

## Product goals

- Teachers create assignments, ordered text/audio questions, per-student links, and grade submissions.
- Students open a personal URL (`/p/<workspace>/homework/t/<token>`), answer on mobile or desktop, record short audio answers, review, and submit once.
- Platform features exercised: capability links (`meadow_rt.link_token_hash()`), anonymous RLS, manifest-gated file uploads, iframe `permissions: [microphone]`, protected exports/actions shared from teacher → student app.

## Data model (homework-teacher)

| Table | Purpose |
|-------|---------|
| `assignments` | Title, `instructions_md`, `due_at`, `grades_released`, `owner_id` → teacher name via `meadow_users` |
| `questions` | `position`, `kind` (`text` \| `audio`), `prompt_md`, `text_mode`, `audio_limit_sec`, `max_attempts`, optional `prompt_audio_id` |
| `student_links` | `student_name`, optional `email`, `token_hash` (SHA-256 hex of URL token), `revoked_at`, `expires_at` |
| `submissions` | One per link; `status` `not_started` → `in_progress` → `submitted` → `graded` |
| `answers` | `text_value` and/or `audio_file_id`; grading `score` / `feedback`; trigger enforces max audio attempts while draft |

Student app imports **protected** exports: `student_assignment_v2`, `student_questions_v1`, and actions `student_ensure_submission`, `student_save_answer`, `student_submit`.

## UI flows

### Teacher (`examples/homework-teacher`)

1. **Dashboard** — cards per assignment (due date, submission counts, avg score).
2. **Assignment** — tabs: **Builder** (drag-reorder questions, text/audio, limits), **Students** (add student → mint token, copy link, regenerate), **Submissions** (inbox → grade).
3. **Grading** — per-question text/audio playback, score + feedback, mark graded + total; **Release grades** toggles `grades_released` on the assignment.

### Student (`examples/homework`)

1. **Welcome** — title, teacher, due, instructions, question count → **Start**.
2. **Questions** — progress bar; text (autosave on blur) or ring audio recorder (manifest upload slot `audio_file_id`); back/next.
3. **Review** — summary → **Submit** (locks submission).
4. **Done** — submitted state; when grades are released, show total score and per-question feedback.

Both apps use shell `useTheme()` so light and dark mode follow Meadow chrome.

## Rebuild steps (in order)

### Step 1 — Hooks and toolchain

```bash
make hooks   # once per clone; never git commit --no-verify
(cd web && npm ci && npm run build)
go build ./... && go vet ./...
```

### Step 2 — Teacher manifest

Edit `examples/homework-teacher/meadow.yaml`:

- Tables, RLS (internal + link-token paths for student reads), hooks on `answers` for attempt limits.
- Queries: `dashboard`, `assignment_detail`, `inbox`, `grade_view`.
- Actions: CRUD for assignments/questions/links, grading, and shared student actions with `allow_anonymous` where needed.
- `uploads.enabled` for teacher prompt audio (future); file args on `student_save_answer.audio_file_id`.
- Exports: `student_assignment_v2`, `student_questions_v1`, and action exports shared with `app:homework`.

Validate: `go run ./cmd/meadow validate examples/homework-teacher`

### Step 3 — Student manifest

Edit `examples/homework/meadow.yaml`:

- `access.public: true`, `link_check: context`, `permissions: [microphone]`.
- `uploads` slot `audio_file_id` (MIME sniff, size, anonymous + `require_link_token`).
- Imports from homework-teacher exports; queries `context` / `questions` with `allow_anonymous: true`.

Validate: `go run ./cmd/meadow validate examples/homework`

### Step 4 — Teacher UI

Implement `examples/homework-teacher/src/main.tsx`: dashboard, builder, students, inbox, grading. Hash tokens client-side; never store raw tokens server-side.

### Step 5 — Student UI

Implement `examples/homework/src/main.tsx`: welcome → questions → review → done; `MediaRecorder` + `uploadFile` for audio; respect `max_attempts` errors from the server.

### Step 6 — Seed

`internal/seed/homework.go`: demo assignment **Photosynthesis check-in**, text + audio questions, link token `demo-seed-student-link-token-0001`, enable public audience on `homework`.

Reset locally:

```bash
scripts/dev-reset.sh   # Postgres + seed (use Go 1.24+; avoid GOTOOLCHAIN=local if toolchain is older)
```

Publish examples (after login): `go run ./cmd/meadow publish examples/homework-teacher` and `examples/homework`.

### Step 7 — Automated tests (local Postgres + MCP)

```bash
go test ./internal/server/ -run 'Homework|CapabilityLink'
go test ./internal/mcpserver/ -run Homework
```

MCP (server on `http://localhost:8080/mcp`, session or PAT):

- `run_query` on `homework-teacher` / `dashboard` → contains `Photosynthesis check-in`.

Student anonymous HTTP flow is covered by `TestHomeworkStudentSubmitE2E`.

### Step 8 — Browser QA (local only)

Use **http://localhost:8080** (not remote demo).

| Check | URL / action |
|-------|----------------|
| Teacher login | `admin@meadow.local` / seed password from dev docs |
| Teacher app | Workspace **Acme Sales** → **Homework (Teacher)** |
| Student link | `http://localhost:8080/p/acme-sales/homework/t/demo-seed-student-link-token-0001` |
| Themes | Shell light + dark; public `/p/…` pages read `localStorage.meadow-theme` (`light`, `dark`, or `system`) |
| Viewports | ~375px mobile and desktop width |

Verify: start assignment, answer text, record/upload audio, submit; teacher grades and releases; student sees scores. Screenshots only when useful.

## Deferred (not in this rebuild)

- Teacher prompt-audio upload UI, waveform on grading playback, Playwright e2e in CI.
