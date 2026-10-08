import { useEffect, useState } from 'react';
import { APP_URL } from '../config';
import { Icon } from '../ui';

const links = [
  ['Product', '#product'],
  ['Agents', '#agents'],
  ['Integrations', '#integrations'],
  ['Security', '#security'],
  ['Pricing', '#pricing'],
  ['Compare', '#compare'],
  ['FAQ', '#faq'],
];

export function Nav() {
  const [scrolled, setScrolled] = useState(false);
  const [open, setOpen] = useState(false);
  const [theme, setTheme] = useState(() => document.documentElement.dataset.theme || 'light');
  useEffect(() => {
    const on = () => setScrolled(window.scrollY > 8);
    on();
    window.addEventListener('scroll', on, { passive: true });
    return () => window.removeEventListener('scroll', on);
  }, []);
  const toggle = () => {
    const t = theme === 'dark' ? 'light' : 'dark';
    document.documentElement.dataset.theme = t;
    localStorage.setItem('meadow-site-theme', t);
    setTheme(t);
  };
  return (
    <header className={`nav ${scrolled ? 'scrolled' : ''}`}>
      <div className="wrap">
        <a className="brand" href="#top" aria-label="Meadow home">
          <img src="/favicon.svg" alt="" width={26} height={26} />
          Meadow
        </a>
        <nav id="nav-links" className={`nav-links ${open ? 'open' : ''}`} aria-label="Sections">
          {links.map(([l, h]) => (
            <a key={h} href={h} onClick={() => setOpen(false)}>
              {l}
            </a>
          ))}
        </nav>
        <div className="nav-right">
          <button className="icon-btn" onClick={toggle} aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}>
            <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={18} />
          </button>
          <a className="btn ghost sm signin" href={`${APP_URL}/login`}>
            Sign in
          </a>
          <a className="btn primary sm" href="#pricing">
            Get started
          </a>
          <button className="icon-btn menu-btn" onClick={() => setOpen(!open)} aria-expanded={open} aria-controls="nav-links" aria-label="Menu">
            <Icon name={open ? 'x' : 'menu'} size={18} />
          </button>
        </div>
      </div>
    </header>
  );
}
