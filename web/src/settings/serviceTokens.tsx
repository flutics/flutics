import { useTranslation } from 'react-i18next';
import { TokenManager } from './tokenManager';
import { useShell } from '../shell';
import { PageH } from '../util';

export function ServiceTokensAdmin() {
  const { t } = useTranslation();
  const { ws } = useShell();
  return (
    <div className="pg">
      <PageH
        title={t('Service tokens')}
        sub={t('Machine tokens for CI and automation, scoped to this workspace.')}
      />
      <TokenManager
        listPath={`/workspaces/${ws.slug}/service-tokens`}
        createPath={`/workspaces/${ws.slug}/service-tokens`}
        deletePath={(id) => `/workspaces/${ws.slug}/service-tokens/${id}`}
        blurb=""
        createLabel={t('Create service token')}
        defaultScopes={['apps:read', 'apps:update']}
      />
    </div>
  );
}

export function InstanceServiceTokensAdmin() {
  const { t } = useTranslation();
  return (
    <div className="pg">
      <PageH
        title={t('Service tokens')}
        sub={t('Instance-wide machine tokens for CI and automation.')}
      />
      <TokenManager
        listPath="/admin/service-tokens"
        createPath="/admin/service-tokens"
        deletePath={(id) => `/admin/service-tokens/${id}`}
        blurb=""
        createLabel={t('Create instance token')}
        defaultScopes={['apps:read', 'apps:update', 'workspaces:update', 'instance:admin']}
        withInstanceScopes
      />
    </div>
  );
}