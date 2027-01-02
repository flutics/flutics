// Bootstraps an app inside the sandboxed iframe: waits for the shell handshake,
// loads the app bundle and renders it inside antd's ConfigProvider with the
// workspace theme. Theme changes from the shell re-render live.
import React from 'react';
import { createRoot } from 'react-dom/client';
import { App as AntApp, ConfigProvider } from 'antd';
import enUS from 'antd/locale/en_US';
import ptBR from 'antd/locale/pt_BR';
import { config, getLocale, ready, useLocale, usePrimaryColor, useTheme } from './sdk.js';
import { fluticsThemeConfig } from './fluticsTheme.js';

class Boundary extends React.Component {
  constructor(p) {
    super(p);
    this.state = { error: null };
  }
  static getDerivedStateFromError(error) {
    return { error };
  }
  componentDidCatch(error) {
    window.parent.postMessage({ type: 'flutics:error', message: String(error && error.message) }, config.shell);
  }
  render() {
    if (this.state.error) {
      return (
        <div style={{ padding: 24, fontSize: 13 }}>
          <b>{document.documentElement.lang === 'pt-BR' ? 'Este app falhou.' : 'This app crashed.'}</b>
          <pre style={{ whiteSpace: 'pre-wrap', opacity: 0.7 }}>{String(this.state.error.message || this.state.error)}</pre>
        </div>
      );
    }
    return this.props.children;
  }
}

function Host({ Component }) {
  const mode = useTheme();
  const locale = useLocale();
  const primaryOverride = usePrimaryColor();
  const isDark = mode === 'dark';
  React.useEffect(() => {
    document.documentElement.dataset.theme = mode;
    document.documentElement.style.colorScheme = mode;
  }, [mode]);
  React.useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);
  return (
    <ConfigProvider
      locale={locale === 'pt-BR' ? ptBR : enUS}
      theme={fluticsThemeConfig({ dark: isDark, primary: primaryOverride })}
    >
      <AntApp>
        <Boundary>
          <Component />
        </Boundary>
      </AntApp>
    </ConfigProvider>
  );
}

async function main() {
  const el = document.getElementById('root');
  await ready();
  document.documentElement.lang = getLocale();
  let mod;
  try {
    mod = await import(config.bundle);
  } catch (e) {
    el.textContent = document.documentElement.lang === 'pt-BR' ? 'Não foi possível carregar este app.' : 'Could not load this app.';
    window.parent.postMessage({ type: 'flutics:error', message: String(e && e.message) }, config.shell);
    return;
  }
  if (typeof mod.mount === 'function') {
    mod.mount(el, { config, locale: getLocale() });
    return;
  }
  const Component = mod.default;
  if (!Component) {
    el.textContent = document.documentElement.lang === 'pt-BR' ? 'Este app não tem export default.' : 'This app has no default export.';
    return;
  }
  createRoot(el).render(<Host Component={Component} />);
}

main();
