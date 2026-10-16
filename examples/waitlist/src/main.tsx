import { useAction } from '@meadow/sdk';

export default function App() {
  const join = useAction('join');
  return (
    <div style={{ fontFamily: 'system-ui', maxWidth: 420, margin: '4rem auto', padding: 24 }}>
      <h1>Join the waitlist</h1>
      <p>We will email you when we launch.</p>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          const email = (e.currentTarget.elements.namedItem('email') as HTMLInputElement).value;
          await join({ email });
          alert('Thanks — you are on the list.');
        }}
      >
        <input name="email" type="email" required placeholder="you@example.com" style={{ width: '100%', padding: 8, marginBottom: 12 }} />
        <button type="submit">Sign up</button>
      </form>
    </div>
  );
}
