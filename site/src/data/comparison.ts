// Comparison table. Keep claims factual, conservative and dated; update `asOf`
// whenever a cell changes. Sources: each vendor's public website and docs.

export const comparison = {
  asOf: 'November 2026',
  disclaimer:
    'Based on each vendor’s public website and documentation as of November 2026. Products change quickly; check the vendor before deciding. Trademarks belong to their owners.',
  products: ['Meadow', 'Retool', 'Appsmith', 'Budibase', 'Superblocks', 'Lovable / Bolt', 'Power BI'],
  rows: [
    {
      label: 'Main use',
      cells: [
        'Internal apps on your Postgres',
        'Internal tools',
        'Internal tools',
        'Internal tools, forms and portals',
        'Internal tools',
        'Full apps generated from prompts',
        'Reports and dashboards',
      ],
    },
    {
      label: 'How apps are built',
      cells: [
        'YAML manifest + React code, CLI or agent',
        'Visual builder with JavaScript',
        'Visual builder with JavaScript',
        'Visual builder',
        'Visual builder with code and AI',
        'Chat prompts that generate code',
        'Power BI Desktop and the web service',
      ],
    },
    {
      label: 'Self-hosting',
      cells: ['Yes, free', 'Yes', 'Yes', 'Yes', 'Data-plane agent in your network', 'No, hosted (code can be exported)', 'Report Server for on-premises reports'],
    },
    {
      label: 'Open-source licence',
      cells: ['No, source available', 'No', 'Yes, open source', 'Yes, open source', 'No', 'Bolt’s bolt.new repo is open source; Lovable no', 'No'],
    },
    {
      label: 'Per-user access enforced in the database',
      cells: ['Postgres row-level security on every query', 'Configured per tool or data source', 'Configured per tool or data source', 'Configured per table and role', 'Configured per tool or data source', 'Depends on the generated backend', 'Row-level security in the semantic model'],
    },
  ],
} as const;
