import { useShell } from './shell';

export function Forbidden() {
  const { go } = useShell();
  return (
    <div className="pg">
      <div className="empty" style={{ maxWidth: 420, margin: '48px auto' }}>
        <h2 style={{ marginBottom: 8, color: 'var(--tx)' }}>403</h2>
        <p>You don’t have permission to view this page.</p>
        <button type="button" className="btn" style={{ marginTop: 16 }} onClick={() => go('home')}>
          Back to home
        </button>
      </div>
    </div>
  );
}
