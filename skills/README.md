# Flutics agent skills

Three skills replace the monolithic `flutics-apps` guide:

| Skill | Use when |
|-------|----------|
| [flutics-app-builder](./flutics-app-builder/SKILL.md) | `flutics.yaml`, tables/RLS, queries/actions, SDK UI |
| [flutics-cross-app](./flutics-cross-app/SKILL.md) | Exports, imports, grants, app events |
| [flutics-cli-publish](./flutics-cli-publish/SKILL.md) | `flutics` CLI, publish, MCP, bundles, CI tokens |

**Install**

- **Claude Code:** `cp -r skills/flutics-* ~/.claude/skills/` (or project `.claude/skills/`).
- **Cursor:** copy each `SKILL.md` into `.cursor/rules/`, or `@`-reference these paths from `AGENTS.md`.
- **Codex / OpenCode:** point `AGENTS.md` at the `skills/flutics-*/SKILL.md` paths (they read `AGENTS.md`).

No separate packaging — plain Markdown with YAML frontmatter (`name`, `description`).