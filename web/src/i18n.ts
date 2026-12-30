import i18next from 'i18next';
import { initReactI18next } from 'react-i18next';
import en from './locales/en';
import ptBR from './locales/pt-BR';
import { browserLanguages, resolveLocale, type Locale } from './locale';

const initialLocale = resolveLocale(undefined, browserLanguages());
if (typeof document !== 'undefined') document.documentElement.lang = initialLocale;
void i18next.use(initReactI18next).init({
  resources: { en: { translation: en }, 'pt-BR': { translation: ptBR } },
  lng: initialLocale,
  fallbackLng: 'en',
  supportedLngs: ['en', 'pt-BR'],
  keySeparator: false,
  nsSeparator: false,
  interpolation: { escapeValue: false },
  react: { useSuspense: false },
});

export function activeLocale(): Locale {
  return i18next.language === 'pt-BR' ? 'pt-BR' : 'en';
}

export function applyLocale(locale: Locale): void {
  if (i18next.language !== locale) void i18next.changeLanguage(locale);
  if (typeof document !== 'undefined') document.documentElement.lang = locale;
}

export default i18next;
