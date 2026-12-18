import { TokenManager } from './tokenManager';
import { useShell } from '../shell';
import { PageH } from '../util';

export function ServiceTokensAdmin() {
  const { ws } = useShell();
  return (
    <div className="pg">
      <PageH
        title="Service tokens"
        sub="Machine tokens for CI and automation, scoped to this workspace."
      />
      <TokenManager
        listPath={`/workspaces/${ws.slug}/service-tokens`}
        createPath={`/workspaces/${ws.slug}/service-tokens`}
        deletePath={(id) => `/workspaces/${ws.slug}/service-tokens/${id}`}
        blurb=""
        createLabel="Create service token"
        defaultScopes={['apps:read', 'apps:update']}
      />
    </div>
  );
}

export function InstanceServiceTokensAdmin() {
  return (
    <div className="pg">
      <PageH
        title="Service tokens"
        sub="Instance-wide machine tokens for CI and automation."
      />
      <TokenManager
        listPath="/admin/service-tokens"
        createPath="/admin/service-tokens"
        deletePath={(id) => `/admin/service-tokens/${id}`}
        blurb=""
        createLabel="Create instance token"
        defaultScopes={['apps:read', 'apps:update', 'workspaces:update', 'instance:admin']}
        withInstanceScopes
      />
    </div>
  );
}