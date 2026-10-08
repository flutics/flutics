export const faq = [
  {
    q: 'What is a Meadow app?',
    a: 'A meadow.yaml manifest that declares tables, row-level security policies, typed queries and actions, plus a small React screen. Meadow migrates the schema on publish, runs every query as the signed-in user and serves the screen inside the shell.',
  },
  {
    q: 'Do I need to know React?',
    a: 'Basic React helps. Most screens are a table, a form and a few buttons built from the bundled component library. Coding agents can scaffold, validate and publish apps through the CLI or the MCP server, and you review the code like any other change.',
  },
  {
    q: 'Where does my data live?',
    a: 'In your Postgres. Each app gets its own schema and database role. Bundles go to local disk or S3-compatible storage (AWS S3, Cloudflare R2, MinIO). Nothing is copied to a Meadow-run service when you self-host.',
  },
  {
    q: 'How do I self-host?',
    a: 'Run the container with a Postgres URL: docker compose up starts Postgres and Meadow on port 8080. For production, run several tasks behind a load balancer with RDS and, optionally, Redis or Valkey for shared rate limits. All instances coordinate through Postgres.',
    id: 'self-host',
  },
  {
    q: 'Does Meadow send telemetry?',
    a: 'Self-hosted installs send one anonymous report a day: version, platform and bucketed counts such as "10-99 users". No names, emails, hostnames, IP addresses, app names, SQL or data. Admins can see the exact payload in Settings and turn it off there, or with MEADOW_TELEMETRY=off or DO_NOT_TRACK=1.',
  },
  {
    q: 'Can AI agents build apps on Meadow?',
    a: 'Yes. Meadow serves an MCP server at /mcp on your own domain, authenticated with personal access tokens, and ships a stdio server in the CLI. Agents get the same permissions as the token owner, and every publish is versioned and audited.',
  },
  {
    q: 'Which databases can apps query?',
    a: 'Apps read and write Meadow’s Postgres, one schema per app, and can import other apps’ exported views. Snowflake connections can already be registered and declared in a manifest; running Snowflake queries is in development.',
  },
  {
    q: 'Are the prices final?',
    a: 'No. They are indicative and will be confirmed at general availability. The Community edition stays free to self-host.',
  },
];
