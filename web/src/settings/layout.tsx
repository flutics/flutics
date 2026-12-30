import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Navigate, useParams } from 'react-router-dom';
import { Drawer, Grid, Layout, Menu, type MenuProps } from 'antd';
import { MenuOutlined } from '@ant-design/icons';
import { useShell } from '../shell';
import { PageH } from '../util';
import { findSettingsPage, firstSettingsPath, settingsLegacyTabRedirect, settingsPages, settingsUnknownPageRedirect, type SettingsSection } from './registry';
import { settingsPagePath } from './paths';

const { useBreakpoint } = Grid;

const sectionTitles: Record<SettingsSection, string> = {
  account: 'Account',
  workspace: 'Workspace',
  instance: 'Instance',
  org: 'Organization',
};

function useSettingsCtx() {
  const { can, canOrg, me, ws } = useShell();
  return useMemo(() => ({ can, canOrg, me, ws }), [can, canOrg, me, ws]);
}

export function SettingsIndex() {
  const ctx = useSettingsCtx();
  const { path } = useShell();
  const dest = firstSettingsPath(ctx);
  if (!dest) return null;
  return <Navigate to={settingsPagePath(path, dest)} replace />;
}

export function SettingsLegacyTab() {
  const { tab = '' } = useParams();
  const ctx = useSettingsCtx();
  const { path } = useShell();
  const to = settingsLegacyTabRedirect(ctx, tab, path);
  if (!to) return null;
  return <Navigate to={to} replace />;
}

export function SettingsPageRoute() {
  const { section = '', page = '' } = useParams();
  const ctx = useSettingsCtx();
  const { path } = useShell();
  const found = findSettingsPage(ctx, section, page);
  if (!found) {
    const to = settingsUnknownPageRedirect(ctx, section, page, path);
    if (!to) return null;
    return <Navigate to={to} replace />;
  }
  return found.element();
}

export function SettingsLayout() {
  const { t } = useTranslation();
  const ctx = useSettingsCtx();
  const { section = '', page = '' } = useParams();
  const grouped = settingsPages(ctx);
  const screens = useBreakpoint();
  const narrow = !screens.md;
  const [drawerOpen, setDrawerOpen] = useState(false);

  const selected = findSettingsPage(ctx, section, page)
    ? `${section}/${page}`
    : firstSettingsPath(ctx) || '';

  const menuItems: MenuProps['items'] = [];
  for (const sec of ['account', 'workspace', 'instance', 'org'] as SettingsSection[]) {
    const list = grouped[sec];
    if (!list.length) continue;
    menuItems.push({
      type: 'group',
      label: t(sectionTitles[sec]),
      children: list.map((p) => ({
        key: `${p.section}/${p.key}`,
        label: t(p.label),
      })),
    });
  }

  const { go } = useShell();

  const menu = (
    <Menu
      mode="inline"
      selectedKeys={selected ? [selected] : []}
      items={menuItems}
      onClick={({ key }) => {
        setDrawerOpen(false);
        go(`settings/${key}`);
      }}
      style={{ borderInlineEnd: 0, background: 'transparent' }}
    />
  );

  return (
    <div className="pg settings-layout">
      <PageH title={t('Settings')} />
      {narrow && (
        <button type="button" className="btn sm settings-menu-btn" onClick={() => setDrawerOpen(true)} aria-label={t('Settings sections')}>
          <MenuOutlined /> {sectionTitles[(section as SettingsSection) || 'account'] ? t(sectionTitles[(section as SettingsSection) || 'account']) : t('Menu')}
        </button>
      )}
      <Layout className="settings-shell" hasSider={!narrow}>
        {!narrow && (
          <Layout.Sider width={220} className="settings-sider" theme="light">
            {menu}
          </Layout.Sider>
        )}
        <Layout.Content className="settings-content">{<SettingsPageRoute />}</Layout.Content>
      </Layout>
      <Drawer title={t('Settings')} placement="left" open={narrow && drawerOpen} onClose={() => setDrawerOpen(false)} width={280} className="settings-drawer">
        {menu}
      </Drawer>
    </div>
  );
}
