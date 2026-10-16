# Meadow Homework: Design Doc and Build Plan

## Goal
A complete homework product made of two Meadow apps:
- `homework-teacher` is internal and needs sign-in.
- `homework` is public and needs no login.

It must beat Google Forms and Moodle on clarity and polish, and be mobile-first. The current version is broken end to end, so treat this as a rebuild of both app UIs. Keep the platform pieces that already work:
- capability links, using a hash-only `link_check`
- manifest-gated Postgres uploads
- the CSP `media-src` rule
- the `guard_student_answer` trigger

## Bugs reported by the owner (all must be fixed and verified in a browser)
1. The teacher can't see student answers to grade them.
2. The student page doesn't show existing questions, and answering doesn't work.
3. Dark mode is broken: colours are unreadable and the shell theme isn't applied.
4. Links built outside the current session have no Regenerate button.
5. Generated links 404. Example: `https://meadow-demo-content.onrender.com/p/acme-sales/homework/t/<64-hex>`. Two bugs here:
   - (a) The link uses the CONTENT origin. It must use the main app origin, from the public base URL in the shell config, e.g. `https://meadow-demo.onrender.com/p/acme-sales/homework/t/<token>`.
   - (b) The path holds a 64-hex value, which looks like the token HASH, not the raw token. Only the raw token goes into the URL; only the hash is stored.
6. Teacher actions must never prompt for the teacher's name; use the signed-in user.

## Data model (homework-teacher owns it; `homework` imports exports)
- **classes**: id, name, owner_id (current user), created_at.
- **students**: id, class_id, name, email (optional), created_at.
- **assignments**: id, class_id, title, instructions (markdown), due_at, status (draft, published, closed), grades_released bool, owner_id, created_at.
- **questions**: id, assignment_id, position, kind (text, long_text, audio, single_choice, multi_choice), prompt (markdown), options jsonb, points, audio_time_limit_s (default 60, range 5–600), required bool.
- **student_links**: id, assignment_id, student_id, token_hash, created_at, revoked_at, last_opened_at. There is one active link per (assignment, student).
  - Regenerate revokes the old link and creates a new one.
  - The raw token is returned ONCE by the create or regenerate action. Store it nowhere, and show the full URL to copy.
  - Because of that, the UI can't re-show old links. Instead it shows a "Copy new link" button, which regenerates the link after a confirmation in the app's own UI.
- **submissions**: id, assignment_id, student_id, status (not_started, in_progress, submitted, graded), started_at, submitted_at, total_score, feedback.
- **answers**: id, submission_id, question_id, text_value, choice_value jsonb, file_id, score, feedback, updated_at.

Use the existing guard trigger approach: answers lock once submitted, and attempts are enforced on the server.

### Exports used by the student app (bump to v3 if the shape changes)
- `student_context_v3`: assignment title, instructions, due date, teacher display name, question count, submission status, and a `grades_released` flag. Scope it with the link token hash.
- `student_questions_v3`: questions in order, plus the student's own answers, with scores and feedback only after grades are released.
- Actions: `start_submission`, `save_answer` (upsert), `submit`.

### Teacher queries
- Assignments with counts: assigned, started, submitted, graded.
- The submissions inbox per assignment, with each student's status.
- Submission detail: every question with the student's answer, including an audio player, plus score and feedback inputs.

## RLS rules
- Internal users who own the class have full access.
- Anonymous visitors only see rows joined through a non-revoked student link whose `token_hash` equals `encode(meadow_rt.link_token_hash(),'hex')`. That covers the assignment, its questions, their own submission and their own answers. Every table in the export view's joins needs this rule; this was the earlier assignments bug.
- Anonymous visitors can create and update only their own submission and answers, and only while the submission is not submitted.

## Teacher UX (desktop-first but fully responsive)
Use the app's own custom design system, not antd defaults: clean typography (Inter or system fonts), a soft accent colour, 12px radius cards, generous spacing and subtle shadows. Full light AND dark theme driven by the shell's theme from the init message, using CSS variables, and checked for contrast in both. Never use prompt, alert or confirm; use in-app modals and drawers.

1. **Home:** assignment cards showing title, class, due date and a progress bar of submitted out of assigned, with a "New assignment" button. Filter tabs: Drafts, Active, Closed.
2. **Classes and Students:** create a class, add students inline (name and email) with paste of several lines to bulk add, and remove a student.
3. **Assignment builder, at `/assignment/:id/edit`:**
   - a title and markdown instructions
   - a due date
   - a list of questions with inline editing, type switching, drag to reorder, duplicate and delete
   - for audio questions, a time limit slider
   - points per question
   - a live preview toggle that shows the student view
   - publishing that assigns the assignment to a class
4. **Students tab, per assignment:** each student's status chip and last opened time, with "Copy new link" (copies the URL with the app origin) and "Revoke" actions. "Copy all links" exports a CSV of names and URLs, which regenerates all links after confirmation.
5. **Grading, at `/assignment/:id/grade/:studentId`:**
   - a split view: the student list on the left, the answers on the right
   - an audio player with its duration
   - a score per question that sums to a total, and feedback per question plus overall
   - keyboard shortcuts J/K to move between students
   - "Release grades" for the whole assignment
   - every page has its own URL and uses real links, per Meadow's deep-link rules (`Link`, `useAppRoute`)

## Student UX (mobile-first, 360px and up)
1. **Welcome card:** assignment title, teacher, due date, the number of questions and an estimated time, with a big "Start" button.
2. **One question per screen,** with a progress bar at the top and Back/Next buttons. Answers autosave and show a "Saved" tick.
   - **Text:** an auto-growing textarea.
   - **Choice:** large tappable option cards.
   - **Audio:**
     - a big round record button with ONE circular countdown ring that stops automatically at the limit
     - playback, re-record and delete afterwards
     - clear handling of microphone permission errors
     - MediaRecorder with format fallback (webm/opus, then mp4 for iOS Safari)
     - the upload starts automatically when recording stops, with a progress indicator
3. **Review screen:** a list of answers, with missing required ones flagged, and a Submit button with an in-app confirmation.
4. **Success screen.**
5. **Re-opening a submitted link** shows "Already submitted on <date>", read-only, plus grades and feedback once released.
6. **Error states:**
   - an invalid or revoked link gets a friendly full-page message, never a blank 404
   - expired or closed assignments get their own message
7. Light and dark themes both follow `prefers-color-scheme`.

## Step-by-step implementation
1. Reproduce every reported bug locally: run a local Meadow with Postgres, publish both apps through the local MCP, and use the browser. Write down the root causes.
2. Fix link generation, both the origin and raw token vs hash, and the content-origin `/p/` route. Return 404 only when nothing exists; otherwise the public shell should redirect to or render the main origin.
3. Make the schema and export changes above, with a non-destructive migration. The demo's data is disposable, so a v3 export is fine.
4. Fix RLS so anonymous link holders can read the questions and save and submit answers, and teachers can read all answers. Add Go end-to-end tests covering:
   - create class, student and assignment, add questions, and generate a link
   - the student opens the link, loads the questions (non-empty), saves text and audio answers, and submits
   - the teacher sees the answers and the audio URL, grades, and releases grades
   - the student sees their grade
   - a regenerated link makes the old link return 403
5. Build the teacher UI as above.
6. Build the student UI as above.
7. Wire light and dark theme through CSS variables, driven by the shell's theme.
8. Browser QA (this task is allowed to use a browser). Walk through the whole flow at 390px and 1280px wide, in light and dark mode. Take a few screenshots of key screens into /opt/cursor/artifacts for the owner. Keep screenshots to the minimum needed, and record no videos.
9. Run the pre-commit hook (`make hooks`), never `--no-verify`. Run the targeted tests, then push to main.
10. Report the commit, the screenshots, and any known gaps.

## Constraints
- No real personal names in seeds; use "Ms. Rivera" and "Student A/B/C".
- No filler copy in the UI.
- Keep platform changes minimal and secure.
