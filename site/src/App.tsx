import { Nav } from './sections/Nav';
import { Hero } from './sections/Hero';
import { Motion } from './sections/Motion';
import { Productivity } from './sections/Productivity';
import { Features } from './sections/Features';
import { Agents } from './sections/Agents';
import { Integrations } from './sections/Integrations';
import { Security } from './sections/Security';
import { Pricing } from './sections/Pricing';
import { Compare } from './sections/Compare';
import { Faq } from './sections/Faq';
import { Contact } from './sections/Contact';
import { Signup } from './sections/Signup';
import { ExitModal } from './sections/ExitModal';
import { Cta, Footer } from './sections/Footer';

export function App() {
  return (
    <>
      <a className="skip" href="#main">
        Skip to content
      </a>
      <Nav />
      <main id="main">
        <Hero />
        <Motion />
        <Productivity />
        <Features />
        <Agents />
        <Integrations />
        <Security />
        <Pricing />
        <Compare />
        <Faq />
        <Signup />
        <Contact />
        <Cta />
      </main>
      <Footer />
      <ExitModal />
    </>
  );
}
