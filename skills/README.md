# Flutics agent skills

Four Agent Skills give coding agents the verified Flutics model: manifests, security, testing, MCP operations and Dolibarr migrations.

| Skill | Use when |
|-------|----------|
| [flutics-app-builder](./flutics-app-builder/SKILL.md) | `flutics.yaml`, tables/RLS, SQL queries, actions, `share_with` contracts, SDK UI, validate/publish |
| [flutics-testing-and-review](./flutics-testing-and-review/SKILL.md) | Go/web tests, Playwright E2E (1280x800 + 390x844), security checklist, lean PR review |
| [flutics-mcp-operator](./flutics-mcp-operator/SKILL.md) | Operating a workspace through the platform MCP server, confirmations, audit logs |
| [flutics-dolibarr-migration](./flutics-dolibarr-migration/SKILL.md) | Dolibarr CSV migrations, `apps/import`, load order, encoding edge cases, verification |

## Install

- **Claude Code:** `cp -r skills/flutics-* ~/.claude/skills/` (or project `.claude/skills/`).
- **Cursor:** copy each `skills/flutics-*/` folder into `.cursor/skills/`, or reference the paths from `.cursor/rules/` / `AGENTS.md`.
- **Codex:** point `AGENTS.md` at the `skills/flutics-*/SKILL.md` paths (Codex reads `AGENTS.md`), or copy the folders into your Codex skills directory.
- **OpenCode:** point `AGENTS.md` at the same paths (OpenCode reads `AGENTS.md`), or copy the folders into its skills directory.

The skills are plain Markdown with YAML frontmatter (`name`, `description`) and no build step. `go test ./internal/manifest -run TestSkills` checks their structure, relative links, size and hygiene.
