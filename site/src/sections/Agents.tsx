import { APP_URL } from '../config';
import { Icon, Reveal, SectionHead } from '../ui';

const tools = ['get_manifest_schema', 'scaffold_app', 'validate_manifest', 'publish_app', 'list_workspaces', 'list_apps', 'get_app', 'run_query', 'run_action'];

const items = [
  { icon: 'bot', t: 'MCP server, on by default', d: 'Streamable HTTP at /mcp on your Meadow domain. Same tokens, same permissions, works across every instance.' },
  { icon: 'term', t: 'CLI', d: 'meadow init, dev, publish --dry-run, query. Each publish records the git commit, branch and origin.' },
  { icon: 'spark', t: 'Agent skill', d: 'A SKILL.md that teaches coding agents the manifest format, the SDK and the data-sharing rules.' },
];

export function Agents() {
  const host = APP_URL.replace(/^https?:\/\//, '');
  return (
    <section className="alt" id="agents" aria-labelledby="agents-title">
      <div className="wrap agents">
        <div>
          <SectionHead
            eyebrow="Agentic-first"
            title={<span id="agents-title">Built for coding agents from day one</span>}
            lead="Agents scaffold, validate, publish and test apps through the same API your team uses. Row-level security and roles still apply, because the agent acts as the token’s owner."
          />
          <div className="grid stagger">
            {items.map((f) => (
              <Reveal key={f.t} className="row-item">
                <div className="ico">
                  <Icon name={f.icon} />
                </div>
                <div>
                  <h3>{f.t}</h3>
                  <p className="muted">{f.d}</p>
                </div>
              </Reveal>
            ))}
          </div>
        </div>
        <Reveal className="code-stack">
          <div className="code">
            <div className="code-h">mcp.json</div>
            <pre>
              <code>{`{
  "mcpServers": {
    "meadow": {
      "url": "https://${host}/mcp",
      "headers": { "Authorization": "Bearer mdw_pat_…" }
    }
  }
}`}</code>
            </pre>
          </div>
          <div className="code">
            <div className="code-h">terminal</div>
            <pre>
              <code>{`$ meadow login --url https://${host}
$ meadow init vendor-reviews && cd vendor-reviews
$ meadow publish --dry-run
$ meadow publish`}</code>
            </pre>
          </div>
          <div className="chips" aria-label="MCP tools">
            {tools.map((t) => (
              <span key={t} className="chip mono">
                {t}
              </span>
            ))}
          </div>
        </Reveal>
      </div>
    </section>
  );
}
