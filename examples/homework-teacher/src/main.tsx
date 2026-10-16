import { useCallback, useEffect, useMemo, useState } from 'react';
import dayjs from 'dayjs';
import { filePlayUrl, toast, useAction, useQuery, useTheme } from '@meadow/sdk';

const css = `
.hw-root { --ink:#0f172a; --muted:#64748b; --line:#e2e8f0; --card:#fff; --bg:#f1f5f9; --brand:#4f46e5; --brand2:#6366f1;
  font-family: "DM Sans", ui-sans-serif, system-ui, sans-serif; color:var(--ink); background:var(--bg); min-height:100vh; }
.hw-root.dark { --ink:#f1f5f9; --muted:#94a3b8; --line:#334155; --card:#1e293b; --bg:#0f1115; }
.hw-root.dark .hw-input, .hw-root.dark .hw-textarea, .hw-root.dark .hw-select { background:#0f172a; color:var(--ink); }
.hw-root.dark .hw-tab { background:#1e293b; color:var(--ink); border-color:var(--line); }
.hw-root.dark .hw-tab.on { background:var(--brand); color:#fff; }
.hw-root.dark .hw-q { background:#0f172a; }
.hw-root.dark .hw-btn.s { background:#1e293b; color:var(--ink); border-color:var(--line); }
.hw-wrap { max-width:1080px; margin:0 auto; padding:20px 16px 48px; }
.hw-top { display:flex; align-items:center; justify-content:space-between; gap:12px; margin-bottom:20px; }
.hw-h1 { font-size:1.5rem; font-weight:700; margin:0; letter-spacing:-.02em; }
.hw-btn { border:none; border-radius:10px; padding:10px 14px; font-weight:600; cursor:pointer; font:inherit; }
.hw-btn.p { background:var(--brand); color:#fff; }
.hw-btn.s { background:#fff; border:1px solid var(--line); color:var(--ink); }
.hw-btn.ghost { background:transparent; color:var(--brand); padding:6px 8px; }
.hw-grid { display:grid; grid-template-columns:repeat(auto-fill,minmax(280px,1fr)); gap:14px; }
.hw-card { background:var(--card); border-radius:16px; padding:18px; border:1px solid var(--line); box-shadow:0 8px 24px rgba(15,23,42,.04); cursor:pointer; transition:transform .15s; }
.hw-card:hover { transform:translateY(-2px); }
.hw-meta { color:var(--muted); font-size:.875rem; margin-top:6px; }
.hw-tabs { display:flex; gap:8px; margin:16px 0; flex-wrap:wrap; }
.hw-tab { padding:8px 12px; border-radius:999px; border:1px solid var(--line); background:#fff; cursor:pointer; font-weight:600; font-size:.875rem; }
.hw-tab.on { background:var(--brand); color:#fff; border-color:var(--brand); }
.hw-panel { background:var(--card); border:1px solid var(--line); border-radius:16px; padding:16px; margin-bottom:14px; }
.hw-input, .hw-textarea, .hw-select { width:100%; border:1px solid var(--line); border-radius:10px; padding:10px 12px; font:inherit; box-sizing:border-box; }
.hw-textarea { min-height:80px; resize:vertical; }
.hw-row { display:flex; gap:8px; flex-wrap:wrap; align-items:center; }
.hw-q { border:1px solid var(--line); border-radius:12px; padding:12px; margin-bottom:10px; background:#fafafa; }
.hw-q.drag { opacity:.6; }
.hw-table { width:100%; border-collapse:collapse; font-size:.9rem; }
.hw-table th, .hw-table td { text-align:left; padding:10px 8px; border-bottom:1px solid var(--line); }
.hw-pill { display:inline-block; padding:2px 8px; border-radius:999px; font-size:.75rem; font-weight:600; background:#eef2ff; color:#4338ca; }
.hw-grade { border-top:1px solid var(--line); padding-top:12px; margin-top:12px; }
audio { width:100%; margin-top:8px; }
`;

async function tokenHash(raw: string) {
  const buf = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(raw));
  return [...new Uint8Array(buf)].map((b) => b.toString(16).padStart(2, '0')).join('');
}

function newToken() {
  return crypto.randomUUID().replace(/-/g, '') + crypto.randomUUID().replace(/-/g, '');
}

function homeworkUrl(raw: string) {
  const base = window.location.pathname.replace(/\/apps\/[^/]+.*$/, '');
  const ws = base.split('/').filter(Boolean)[1] || 'acme-sales';
  return `${window.location.origin}/p/${ws}/homework/t/${raw}`;
}

export default function TeacherApp() {
  const dark = useTheme() === 'dark';
  const rootCls = dark ? 'hw-root dark' : 'hw-root';
  const { rows, refetch } = useQuery('dashboard', {});
  const [assignmentId, setAssignmentId] = useState<string | null>(null);
  const [tab, setTab] = useState<'questions' | 'students' | 'inbox'>('questions');
  const detail = useQuery('assignment_detail', { assignment_id: assignmentId }, { enabled: !!assignmentId });
  const inbox = useQuery('inbox', { assignment_id: assignmentId }, { enabled: !!assignmentId });
  const [gradeId, setGradeId] = useState<string | null>(null);
  const grade = useQuery('grade_view', { assignment_id: assignmentId, submission_id: gradeId }, { enabled: !!assignmentId && !!gradeId });
  const create = useAction('create_assignment');
  const addQ = useAction('add_question');
  const updQ = useAction('update_question');
  const addLink = useAction('add_student_link');
  const rotate = useAction('rotate_student_link');
  const saveGrade = useAction('save_grade');
  const markGraded = useAction('mark_graded');
  const release = useAction('release_grades');

  const [showNew, setShowNew] = useState(false);
  const [newTitle, setNewTitle] = useState('');
  const [newDue, setNewDue] = useState('');
  const [newInstr, setNewInstr] = useState('');
  const [studentForm, setStudentForm] = useState({ name: '', email: '' });
  const [linkTokens, setLinkTokens] = useState<Record<string, string>>({});
  const [dragId, setDragId] = useState<string | null>(null);

  const questions = useMemo(() => {
    try {
      return JSON.parse(detail.rows[0]?.questions || '[]');
    } catch {
      return [];
    }
  }, [detail.rows]);

  const answers = useMemo(() => {
    try {
      return JSON.parse(grade.rows[0]?.answers || '[]');
    } catch {
      return [];
    }
  }, [grade.rows]);

  const copy = (text: string) => {
    navigator.clipboard.writeText(text);
    toast('Copied');
  };

  const addStudent = async () => {
    if (!assignmentId || !studentForm.name.trim()) return;
    const raw = newToken();
    const hash = await tokenHash(raw);
    const due = detail.rows[0]?.due_at;
    await addLink.run({
      assignment_id: assignmentId,
      student_name: studentForm.name.trim(),
      email: studentForm.email.trim() || null,
      token_hash: hash,
      expires_at: due || null,
    });
    setLinkTokens((m) => ({ ...m, [studentForm.name]: raw }));
    setStudentForm({ name: '', email: '' });
    inbox.refetch();
    toast('Student added');
  };

  const regenerate = async (linkId: string, studentName: string) => {
    const raw = newToken();
    const hash = await tokenHash(raw);
    await rotate.run({ id: linkId, token_hash: hash, revoked_at: null });
    setLinkTokens((m) => ({ ...m, [studentName]: raw }));
    toast('New link generated (previous link revoked)');
    inbox.refetch();
  };

  const reorder = async (fromId: string, toPos: number) => {
    await updQ.run({ id: fromId, position: toPos });
    detail.refetch();
  };

  const onCreate = async () => {
    if (!newTitle || !newDue) return;
    await create.run({
      title: newTitle,
      instructions_md: newInstr || null,
      due_at: new Date(newDue).toISOString(),
    });
    setShowNew(false);
    setNewTitle('');
    setNewDue('');
    setNewInstr('');
    refetch();
    toast('Assignment created');
  };

  const a = detail.rows[0];

  if (!assignmentId) {
    return (
      <div className={rootCls}>
        <style>{css}</style>
        <div className="hw-wrap">
          <div className="hw-top">
            <h1 className="hw-h1">Homework</h1>
            <button type="button" className="hw-btn p" onClick={() => setShowNew(true)}>New assignment</button>
          </div>
          <div className="hw-grid">
            {rows.map((r: any) => (
              <div key={r.id} className="hw-card" onClick={() => setAssignmentId(r.id)}>
                <div style={{ fontWeight: 700 }}>{r.title}</div>
                <div className="hw-meta">{r.teacher_name} · Due {dayjs(r.due_at).format('D MMM YYYY')}</div>
                <div className="hw-meta">{r.submitted || 0}/{r.students || 0} submitted</div>
              </div>
            ))}
          </div>
          {showNew && (
            <div className="hw-panel" style={{ marginTop: 16 }}>
              <h3 style={{ marginTop: 0 }}>New assignment</h3>
              <label className="hw-meta">Title</label>
              <input className="hw-input" value={newTitle} onChange={(e) => setNewTitle(e.target.value)} />
              <label className="hw-meta" style={{ display: 'block', marginTop: 10 }}>Due</label>
              <input className="hw-input" type="datetime-local" value={newDue} onChange={(e) => setNewDue(e.target.value)} />
              <label className="hw-meta" style={{ display: 'block', marginTop: 10 }}>Instructions</label>
              <textarea className="hw-textarea" value={newInstr} onChange={(e) => setNewInstr(e.target.value)} />
              <div className="hw-row" style={{ marginTop: 12 }}>
                <button type="button" className="hw-btn p" onClick={onCreate}>Create</button>
                <button type="button" className="hw-btn s" onClick={() => setShowNew(false)}>Cancel</button>
              </div>
            </div>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className={rootCls}>
      <style>{css}</style>
      <div className="hw-wrap">
        <button type="button" className="hw-btn ghost" onClick={() => { setAssignmentId(null); setGradeId(null); }}>← Assignments</button>
        <h1 className="hw-h1" style={{ marginTop: 8 }}>{a?.title}</h1>
        <div className="hw-meta">{a?.teacher_name} · Due {dayjs(a?.due_at).format('D MMM YYYY, HH:mm')}</div>
        <div className="hw-tabs">
          {(['questions', 'students', 'inbox'] as const).map((t) => (
            <button key={t} type="button" className={`hw-tab${tab === t ? ' on' : ''}`} onClick={() => setTab(t)}>
              {t === 'questions' ? 'Builder' : t === 'students' ? 'Students' : 'Submissions'}
            </button>
          ))}
          <button type="button" className="hw-btn s" style={{ marginLeft: 'auto' }} onClick={() => release.run({ id: assignmentId, grades_released: true })}>Release grades</button>
        </div>

        {tab === 'questions' && (
          <div className="hw-panel">
            <div className="hw-row" style={{ justifyContent: 'space-between', marginBottom: 12 }}>
              <strong>Questions</strong>
              <button
                type="button"
                className="hw-btn p"
                onClick={async () => {
                  await addQ.run({ assignment_id: assignmentId, position: questions.length, kind: 'text', prompt_md: 'New question', text_mode: 'short' });
                  detail.refetch();
                }}
              >
                Add question
              </button>
            </div>
            {questions.map((q: any, i: number) => (
              <div
                key={q.id}
                className={`hw-q${dragId === q.id ? ' drag' : ''}`}
                draggable
                onDragStart={() => setDragId(q.id)}
                onDragOver={(e) => e.preventDefault()}
                onDrop={() => {
                  if (dragId && dragId !== q.id) reorder(dragId, i);
                  setDragId(null);
                }}
              >
                <div className="hw-row">
                  <span className="hw-pill">{q.kind}</span>
                  <span className="hw-meta">#{i + 1}</span>
                </div>
                <textarea
                  className="hw-textarea"
                  value={q.prompt_md || ''}
                  onChange={(e) => updQ.run({ id: q.id, prompt_md: e.target.value }).then(() => detail.refetch())}
                />
                <div className="hw-row" style={{ marginTop: 8 }}>
                  <select
                    className="hw-select"
                    style={{ maxWidth: 120 }}
                    value={q.kind}
                    onChange={(e) => updQ.run({ id: q.id, kind: e.target.value }).then(() => detail.refetch())}
                  >
                    <option value="text">Text</option>
                    <option value="audio">Audio</option>
                  </select>
                  {q.kind === 'audio' && (
                    <input
                      className="hw-input"
                      style={{ maxWidth: 100 }}
                      type="number"
                      value={q.audio_limit_sec || 30}
                      onChange={(e) => updQ.run({ id: q.id, audio_limit_sec: Number(e.target.value) }).then(() => detail.refetch())}
                    />
                  )}
                </div>
              </div>
            ))}
          </div>
        )}

        {tab === 'students' && (
          <div className="hw-panel">
            <strong>Add student</strong>
            <div className="hw-row" style={{ marginTop: 10 }}>
              <input className="hw-input" placeholder="Name" value={studentForm.name} onChange={(e) => setStudentForm({ ...studentForm, name: e.target.value })} />
              <input className="hw-input" placeholder="Email (optional)" value={studentForm.email} onChange={(e) => setStudentForm({ ...studentForm, email: e.target.value })} />
              <button type="button" className="hw-btn p" onClick={addStudent}>Add</button>
            </div>
            <table className="hw-table" style={{ marginTop: 16 }}>
              <thead><tr><th>Student</th><th>Link</th></tr></thead>
              <tbody>
                {inbox.rows.map((r: any) => {
                  const raw = linkTokens[r.student_name];
                  const url = raw ? homeworkUrl(raw) : '';
                  return (
                    <tr key={r.link_id}>
                      <td>{r.student_name}</td>
                      <td className="hw-row">
                        {url ? (
                          <>
                            <button type="button" className="hw-btn s" onClick={() => copy(url)}>Copy</button>
                            <button type="button" className="hw-btn s" onClick={() => regenerate(r.link_id, r.student_name)}>Regenerate</button>
                          </>
                        ) : (
                          <span className="hw-meta">Link created before this session — regenerate to copy</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}

        {tab === 'inbox' && (
          <div className="hw-panel">
            <table className="hw-table">
              <thead><tr><th>Student</th><th>Status</th><th>Submitted</th><th /></tr></thead>
              <tbody>
                {inbox.rows.map((r: any) => (
                  <tr key={r.link_id}>
                    <td>{r.student_name}</td>
                    <td><span className="hw-pill">{r.status}</span></td>
                    <td>{r.submitted_at ? dayjs(r.submitted_at).format('D MMM HH:mm') : '—'}</td>
                    <td>
                      <button type="button" className="hw-btn s" disabled={!r.submission_id} onClick={() => setGradeId(r.submission_id)}>Grade</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        {gradeId && (
          <div className="hw-panel">
            <strong>Grading · {grade.rows[0]?.student_name}</strong>
            {answers.map((an: any) => (
              <GradeRow key={an.question_id} an={an} submissionId={gradeId} saveGrade={saveGrade} />
            ))}
            <button
              type="button"
              className="hw-btn p"
              style={{ marginTop: 12 }}
              onClick={async () => {
                const total = answers.reduce((s: number, x: any) => s + (Number(x.score) || 0), 0);
                await markGraded.run({ id: gradeId, status: 'graded', total_score: total });
                toast('Saved');
                inbox.refetch();
                setGradeId(null);
              }}
            >
              Save & next
            </button>
          </div>
        )}
      </div>
    </div>
  );
}

function GradeRow({ an, submissionId, saveGrade }: { an: any; submissionId: string; saveGrade: any }) {
  const [url, setUrl] = useState('');
  useEffect(() => {
    if (an.audio_file_id) filePlayUrl(an.audio_file_id).then(setUrl).catch(() => {});
  }, [an.audio_file_id]);
  return (
    <div className="hw-grade">
      <div>{an.prompt_md}</div>
      {an.kind === 'text' && <div style={{ marginTop: 6 }}>{an.text_value}</div>}
      {an.kind === 'audio' && url && <audio controls src={url} />}
      <div className="hw-row" style={{ marginTop: 8 }}>
        <input className="hw-input" style={{ maxWidth: 80 }} type="number" placeholder="Score" defaultValue={an.score}
          onBlur={(e) => saveGrade.run({ submission_id: submissionId, question_id: an.question_id, score: Number(e.target.value) })} />
        <input className="hw-input" placeholder="Feedback" defaultValue={an.feedback}
          onBlur={(e) => saveGrade.run({ submission_id: submissionId, question_id: an.question_id, feedback: e.target.value })} />
      </div>
    </div>
  );
}
