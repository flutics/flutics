import { Nav } from './sections/Nav';
import { Hero } from './sections/Hero';
import { Motion } from './sections/Motion';
import { Productivity } from './sections/Productivity';
import { Features } from './sections/Features';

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
      </main>
    </>
  );
}
