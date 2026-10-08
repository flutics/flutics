// Pricing shown on the site. Edit this file only; the Pricing section renders it.
// Prices are placeholders until launch: keep `placeholder: true` while that is so.

export const pricing = {
  placeholder: true,
  note: 'Indicative prices. Final pricing is published at general availability.',
  currency: 'USD',
  plans: [
    {
      id: 'community',
      name: 'Community',
      price: 'Free',
      unit: 'self-hosted',
      blurb: 'The full app platform on your own infrastructure.',
      cta: { label: 'Self-host', href: 'self-host' },
      features: [
        'Unlimited apps and users',
        'Postgres row-level security per app',
        'Catalog, tabs, command palette',
        'CLI and MCP server (stdio and HTTP)',
        'Local accounts and OIDC sign-in',
        'Outbound webhooks and audit events',
        'Community support',
      ],
    },
    {
      id: 'team',
      name: 'Team',
      price: '$15',
      unit: 'per builder / month',
      blurb: 'Hosted by us or self-hosted, for teams shipping apps every week.',
      highlight: true,
      cta: { label: 'Start with Team', href: 'app' },
      features: [
        'Everything in Community',
        'Viewers and members included at no charge',
        'SCIM provisioning (Entra ID, Okta)',
        'Data sharing grants across workspaces',
        'Priority fixes and upgrade help',
        'Email support, next business day',
      ],
    },
    {
      id: 'enterprise',
      name: 'Enterprise',
      price: 'Custom',
      unit: 'annual agreement',
      blurb: 'For regulated teams running Meadow across many workspaces.',
      cta: { label: 'Talk to us', href: 'contact' },
      features: [
        'Everything in Team',
        'Deploy in your AWS account (ECS, RDS, ElastiCache)',
        'Require SSO and custom roles',
        'Snowflake connections (when released)',
        'Security review and DPA',
        'Named support contact and SLA',
      ],
    },
  ],
} as const;

export type Plan = (typeof pricing.plans)[number];
