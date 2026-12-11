export const faq = [
  {
    q: 'What is a Flutics app?',
    a: 'A flutics.yaml manifest that declares tables, row-level security policies, typed queries and actions, plus a small React screen. Flutics migrates the schema on publish, runs every query as the signed-in user and serves the screen inside the shell.',
  },
  {
    q: 'Do I need to know React?',
    a: 'Basic React helps. Most screens are a table, a form and a few buttons built from the bundled component library. Coding agents can scaffold, validate and publish apps through the CLI or the MCP server, and you review the code like any other change.',
  },
  {
    q: 'Where does my data live?',
    a: 'In your Postgres. Each app gets its own schema and database role. Bundles go to local disk or S3-compatible storage (AWS S3, Cloudflare R2, MinIO). Nothing is copied to a Flutics-run service when you self-host.',
  },
  {
    q: 'How do I self-host?',
    a: 'Run the container with a Postgres URL: docker compose up starts Postgres and Flutics on port 8080. For production, run several tasks behind a load balancer with RDS and, optionally, Redis or Valkey for shared rate limits. All instances coordinate through Postgres.',
    id: 'self-host',
  },
  {
    q: 'Does Flutics send telemetry?',
    a: 'Self-hosted installs send one anonymous report a day: version, platform and bucketed counts such as "10-99 users". No names, emails, hostnames, IP addresses, app names, SQL or data. Admins can see the exact payload in Settings and turn it off there, or with FLUTICS_TELEMETRY=off or DO_NOT_TRACK=1.',
  },
  {
    q: 'Can AI agents build apps on Flutics?',
    a: 'Yes. Flutics serves an MCP server at /mcp on your own domain, authenticated with personal access tokens, and ships a stdio server in the CLI. Agents get the same permissions as the token owner, and every publish is versioned and audited.',
  },
  {
    q: 'Which databases can apps query?',
    a: 'Apps read and write Flutics’s Postgres, one schema per app, and can import other apps’ exported views. Snowflake connections are available too: register a connection with OAuth or keypair auth, declare it in a manifest, and set the query’s role (defaulting to the connection’s default role); Snowflake checks the caller may use it.',
  },
  {
    q: 'Are the prices final?',
    a: 'No. Managed Cloud is indicative at $100 a month for up to 50 users, and final pricing is published at general availability. Support and implementation consulting are separate services, quoted after a short call. The self-hosted edition stays free.',
  },
  {
    q: 'What counts as a user?',
    a: 'An active person with an account in your Flutics instance. Viewers and members are included up to the plan limit, and agents act as the person who connected them, so they do not use a separate seat. Public and anonymous app visitors do not count.',
  },
  {
    q: 'Is support included?',
    a: 'Self-hosted includes community support. Managed Cloud includes upgrades, backups and monitoring. A named support retainer and implementation consulting (20 hours across 10 weeks) are sold separately.',
  },
  {
    q: 'Is Flutics open source?',
    a: 'Not in the OSI sense. The code is source-available under the Elastic License 2.0: you can read the code that runs your data, self-host it for your own use, and audit it, but you may not offer it to third parties as a hosted or managed service. The repository is not public today, so the site describes the self-hosted edition as “source available” rather than open source.',
  },
  {
    q: 'Can I move between self-hosted and Managed Cloud?',
    a: 'Yes. Your data is a Postgres database plus your app bundles and manifests, and you can export it at any time. Moving in either direction is a guided migration, not a rewrite.',
  },
];
