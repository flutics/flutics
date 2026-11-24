// Pricing shown on the site. Edit this file only; the Pricing section renders it.
// Prices are placeholders until launch: keep `placeholder: true` while that is so.

export const pricing = {
  placeholder: true,
  note: 'Indicative. Managed Cloud is set up by hand for early customers; final pricing is published at general availability.',
  currency: 'USD',
  plans: [
    {
      id: 'self-hosted',
      name: 'Self-hosted',
      price: 'Free',
      unit: 'on your infrastructure',
      blurb: 'The whole platform, source available, on your own infrastructure. No feature gates, no seat count.',
      cta: { label: 'Self-host', href: 'self-host' },
      features: [
        'Unlimited apps, users and workspaces',
        'Source available: read, self-host or fork it',
        'Postgres row-level security per app',
        'CLI and MCP server (stdio and HTTP)',
        'OIDC SSO and SCIM provisioning',
        'Audit events and signed webhooks',
        'Community support',
      ],
    },
    {
      id: 'managed',
      name: 'Managed Cloud',
      price: '$100',
      unit: 'per month, up to 50 users',
      blurb: 'We run a dedicated Flutics instance and database for you on AWS.',
      highlight: true,
      cta: { label: 'Book a demo', href: 'contact' },
      features: [
        'Dedicated instance and database',
        'Up to 50 users, unlimited apps and workspaces',
        'Upgrades, backups and monitoring included',
        'OIDC SSO and SCIM provisioning',
        '25 GB bundle storage',
        'Export your data at any time',
      ],
    },
    {
      id: 'enterprise',
      name: 'Enterprise',
      price: 'Custom',
      unit: 'annual agreement',
      blurb: 'For regulated companies that need more control and a named contact.',
      cta: { label: 'Book a demo', href: 'contact' },
      features: [
        'Everything in Managed Cloud',
        'More than 50 users and custom limits',
        'Managed Cloud or your own AWS account',
        'SLA and named support',
        'Security review and DPA',
        'Data residency and custom retention',
      ],
    },
  ],
  services: [
    {
      id: 'consulting',
      name: 'Implementation consulting',
      price: 'Quoted',
      unit: '20 hours across 10 weeks',
      blurb: 'A dedicated person helps your team get started: workspace setup, first apps, data model review and a rollout plan.',
      features: [
        'Kickoff and workspace setup',
        'First apps built with your team',
        'Data model and access review',
        'Weekly sessions for 10 weeks',
      ],
    },
    {
      id: 'support',
      name: 'Support',
      price: 'Quoted',
      unit: 'monthly retainer',
      blurb: 'A named contact, response targets and help with upgrades, incidents and reviews.',
      features: [
        'Named contact',
        'Agreed response targets',
        'Upgrade and incident help',
        'Quarterly review',
      ],
    },
  ],
} as const;

export type Plan = (typeof pricing.plans)[number];
export type Service = (typeof pricing.services)[number];
