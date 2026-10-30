import './pages/account';
import './pages/connections';
import './pages/workspace';
import './pages/instance';

export { SettingsLayout, SettingsIndex, SettingsLegacyTab, SettingsPageRoute } from './layout';
export {
  firstSettingsPath,
  findSettingsPage,
  resolveLegacyTab,
  registerSettingsPage,
  settingsPages,
  type SettingsCtx,
  type SettingsPage,
  type SettingsSection,
} from './registry';
