import { Nav } from './sections/Nav';
import { Hero } from './sections/Hero';

export function App() {
  return (
    <>
      <a className="skip" href="#main">
        Skip to content
      </a>
      <Nav />
      <main id="main">
        <Hero />
      </main>
    </>
  );
}
