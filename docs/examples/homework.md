# Homework sample product

Design and rebuild plan: [homework-design.md](homework-design.md).

Two apps demonstrate capability links, classes, manifest-gated audio uploads, and mobile-first student UX.

| App | Slug | Audience |
|-----|------|----------|
| Teacher console | `homework-teacher` | Internal (Acme Sales) |
| Student form | `homework` | Public (`access.public: true`) |

## Data model (homework-teacher)

- `classes`, `students`, `assignments` (draft / published / closed), `questions`, `student_links` (hash only), `submissions`, `answers`
- Student app imports `student_context_v3`, `student_questions_v3`, and actions `start_submission`, `save_answer`, `submit`

## Student links

- URL path uses the **raw** token: `/p/<workspace>/homework/t/<token>` on the **shell** origin (`shell_url` from `GET /api/v1/public/shell-config`).
- Only `token_hash` is stored. Teachers use **Copy new link** to regenerate and copy the full URL.

## Local seed

After `scripts/dev-reset.sh`, **Photosynthesis check-in** is published for **Student A** in class **Biology 101** (teacher **Ms. Rivera**).

Token: `demo-seed-student-link-token-0001`

`http://localhost:8080/p/acme-sales/homework/t/demo-seed-student-link-token-0001`
