import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import dayjs from 'dayjs';
import {
  Link, navigateApp, useAction, useAppRoute, useQuery, useTheme, getShellOrigin, getWorkspaceSlug, toast,
} from '@meadow/sdk';

const css = `
.hw { --bg:#f1f5f9; --card:#fff; --ink:#0f172a; --muted:#64748b; --line:#e2e8f0; --accent:#6366f1;
  font-family: Inter, ui-sans-serif, system-ui, sans-serif; color:var(--ink); background:var(--bg); min-height:100vh; }
.hw.dark { --bg:#0f1115; --card:#171a21; --ink:#f1f5f9; --muted:#94a3b8; --line:#2a2f3a; }
.hw-wrap { max-width:1100px; margin:0 auto; padding:20px 16px 48px; }
.hw-nav { display:flex; gap:12px; margin-bottom:20px; flex-wrap:wrap; }
.hw-nav a { color:var(--accent); text-decoration:none; font-weight:600; }
.hw-card { background:var(--card); border:1px solid var(--line); border-radius:12px; padding:16px; box-shadow:0 6px 20px rgba(15,23,42,.05); margin-bottom:12px; cursor:pointer; }
.hw-btn { border:none; border-radius:10px; padding:10px 14px; font-weight:600; cursor:pointer; font:inherit; }
.hw-btn.p { background:var(--accent); color:#fff; }
.hw-btn.s { background:var(--card); border:1px solid var(--line); color:var(--ink); }
.hw-btn.ghost { background:transparent; color:var(--accent); }
.hw-tabs { display:flex; gap:8px; margin:12px 0; flex-wrap:wrap; }
.hw-tab { padding:8px 12px; border-radius:999px; border:1px solid var(--line); background:var(--card); cursor:pointer; font-weight:600; font-size:.875rem; }
.hw-tab.on { background:var(--accent); color:#fff; border-color:var(--accent); }
.hw-input, .hw-ta, .hw-select { width:100%; border:1px solid var(--line); border-radius:10px; padding:10px; font:inherit; box-sizing:border-box; background:var(--card); color:var(--ink); }
.hw-ta { min-height:72px; resize:vertical; }
.hw-row { display:flex; gap:8px; flex-wrap:wrap; align-items:center; }
.hw-grid { display:grid; grid-template-columns:repeat(auto-fill,minmax(260px,1fr)); gap:12px; }
.hw-meta { color:var(--muted); font-size:.875rem; }
.hw-pill { display:inline-block; padding:2px 8px; border-radius:999px; font-size:.75rem; font-weight:600; background:rgba(99,102,241,.12); color:var(--accent); }
.hw-bar { height:6px; background:var(--line); border-radius:99px; overflow:hidden; margin-top:8px; }
.hw-bar>i { display:block; height:100%; background:var(--accent); }
.hw-split { display:grid; grid-template-columns:240px 1fr; gap:16px; }
@media (max-width:800px) { .hw-split { grid-template-columns:1fr; } }
.hw-q { border:1px solid var(--line); border-radius:12px; padding:12px; margin-bottom:10px; }
.hw-modal-bg { position:fixed; inset:0; background:rgba(0,0,0,.45); display:flex; align-items:center; justify-content:center; z-index:50; padding:16px; }
.hw-modal { background:var(--card); border-radius:12px; padding:20px; max-width:420px; width:100%; border:1px solid var(--line); }
.hw-table { width:100%; border-collapse:collapse; font-size:.9rem; }
.hw-table th, .hw-table td { text-align:left; padding:8px; border-bottom:1px solid var(--line); }
`;

async function tokenHash(raw: string) {
  const buf = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(raw));
  return [...new Uint8Array(buf)].map((b) => b.toString(16).padStart(2, '0')).join('');
}

function newToken() {
  return crypto.randomUUID().replace(/-/g, '') + crypto.randomUUID().replace(/-/g, '').slice(0, 16);
}

function studentLinkUrl(raw: string) {
  const origin = getShellOrigin() || window.location.origin;
  const ws = getWorkspaceSlug() || window.location.pathname.split('/').filter(Boolean)[1] || 'acme-sales';
  return `${origin}/p/${ws}/homework/t/${raw}`;
}

function Modal({ open, title, children, onClose }: { open: boolean; title: string; children: ReactNode; onClose: () => void }) {
  if (!open) return null;
  return (
    <div className="hw-modal-bg" onClick={onClose}>
      <div className="hw-modal" onClick={(e) => e.stopPropagation()}>
        <h3 style={{ marginTop: 0 }}>{title}</h3>
        {children}
      </div>
    </div>
  );
}

function routeParts(path: string) {
  const p = path.replace(/^\//, '');
  const seg = p.split('/').filter(Boolean);
  return seg;
}

export default function TeacherApp() {
  const dark = useTheme() === 'dark';
  const root = dark ? 'hw dark' : 'hw';
  const { path } = useAppRoute();
  const seg = routeParts(path);
  const home = useQuery('home', {});
  const classes = useQuery('classes', {});
  const [tab, setTab] = useState<'draft' | 'active' | 'closed'>('active');
  const [filterClass, setFilterClass] = useState<string | null>(null);
  const [selectedClass, setSelectedClass] = useState<string | null>(null);
  const classStudents = useQuery('class_students', { class_id: selectedClass }, { enabled: !!selectedClass });
  const assignmentId = seg[0] === 'assignment' ? seg[1] : null;
  const edit = useQuery('assignment_edit', { assignment_id: assignmentId }, { enabled: !!assignmentId });
  const studentsTab = useQuery('assignment_students', { assignment_id: assignmentId }, { enabled: !!assignmentId && seg[2] === 'students' });
  const gradeStudentId = seg[0] === 'assignment' && seg[2] === 'grade' ? seg[3] : null;
  const gradeList = useQuery('grade_students', { assignment_id: assignmentId }, { enabled: !!assignmentId && !!gradeStudentId });
  const gradeDetail = useQuery('grade_detail', { assignment_id: assignmentId, student_id: gradeStudentId }, { enabled: !!assignmentId && !!gradeStudentId });

  const createClass = useAction('create_class');
  const addStudent = useAction('add_student');
  const removeStudent = useAction('remove_student');
  const createAsg = useAction('create_assignment');
  const updateAsg = useAction('update_assignment');
  const addQ = useAction('add_question');
  const updQ = useAction('update_question');
  const delQ = useAction('delete_question');
  const createLink = useAction('create_student_link');
  const revokeLink = useAction('revoke_student_link');
  const saveGrade = useAction('save_grade');
  const saveSubGrade = useAction('save_submission_grade');

  const [modal, setModal] = useState<{ kind: string; data?: any } | null>(null);
  const [bulkPaste, setBulkPaste] = useState('');
  const [preview, setPreview] = useState(false);
  const [dragId, setDragId] = useState<string | null>(null);

  const questions = useMemo(() => {
    try { return JSON.parse(edit.rows[0]?.questions || '[]'); } catch { return []; }
  }, [edit.rows]);

  const answers = useMemo(() => {
    try { return JSON.parse(gradeDetail.rows[0]?.answers || '[]'); } catch { return []; }
  }, [gradeDetail.rows]);

  const filteredHome = useMemo(() => {
    let rows = home.rows || [];
    if (tab === 'draft') rows = rows.filter((r: any) => r.status === 'draft');
    if (tab === 'active') rows = rows.filter((r: any) => r.status === 'published');
    if (tab === 'closed') rows = rows.filter((r: any) => r.status === 'closed');
    return rows;
  }, [home.rows, tab]);

  const copy = (t: string) => { navigator.clipboard.writeText(t); toast('Copied'); };

  const regenerateLink = useCallback(async (assignment_id: string, student_id: string, link_id?: string) => {
    if (link_id) await revokeLink.run({ id: link_id, revoked_at: new Date().toISOString() });
    const raw = newToken();
    const hash = await tokenHash(raw);
    await createLink.run({ assignment_id, student_id, token_hash: hash });
    const url = studentLinkUrl(raw);
    copy(url);
    studentsTab.refetch();
    return url;
  }, [createLink, revokeLink, studentsTab]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!gradeStudentId || !gradeList.rows.length) return;
      const idx = gradeList.rows.findIndex((r: any) => r.student_id === gradeStudentId);
      if (e.key === 'j' || e.key === 'J') {
        const next = gradeList.rows[idx + 1];
        if (next) navigateApp(`/assignment/${assignmentId}/grade/${next.student_id}`);
      }
      if (e.key === 'k' || e.key === 'K') {
        const prev = gradeList.rows[idx - 1];
        if (prev) navigateApp(`/assignment/${assignmentId}/grade/${prev.student_id}`);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [gradeStudentId, gradeList.rows, assignmentId]);

  if (seg[0] === 'classes') {
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-wrap">
          <div className="hw-nav"><Link to="/">← Assignments</Link></div>
          <div className="hw-row" style={{ justifyContent: 'space-between' }}>
            <h1 style={{ margin: 0 }}>Classes</h1>
            <button type="button" className="hw-btn p" onClick={() => setModal({ kind: 'new-class' })}>New class</button>
          </div>
          <div className="hw-grid" style={{ marginTop: 16 }}>
            {classes.rows.map((c: any) => (
              <div key={c.id} className="hw-card" onClick={() => setSelectedClass(c.id)}>
                <strong>{c.name}</strong>
                <div className="hw-meta">{c.student_count} students</div>
              </div>
            ))}
          </div>
          {selectedClass && (
            <div style={{ marginTop: 20 }}>
              <h2>Students</h2>
              <div className="hw-row">
                <input className="hw-input" placeholder="Name" id="st-name" />
                <input className="hw-input" placeholder="Email" id="st-email" />
                <button type="button" className="hw-btn p" onClick={async () => {
                  const name = (document.getElementById('st-name') as HTMLInputElement).value.trim();
                  const email = (document.getElementById('st-email') as HTMLInputElement).value.trim();
                  if (!name) return;
                  await addStudent.run({ class_id: selectedClass, name, email: email || null });
                  classStudents.refetch();
                  classes.refetch();
                }}>Add</button>
                <button type="button" className="hw-btn s" onClick={() => setModal({ kind: 'bulk', data: selectedClass })}>Paste list</button>
              </div>
              <table className="hw-table" style={{ marginTop: 12 }}>
                <tbody>
                  {classStudents.rows.map((s: any) => (
                    <tr key={s.id}>
                      <td>{s.name}</td>
                      <td>{s.email || '—'}</td>
                      <td><button type="button" className="hw-btn ghost" onClick={async () => { await removeStudent.run({ id: s.id }); classStudents.refetch(); }}>Remove</button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <Modal open={modal?.kind === 'new-class'} title="New class" onClose={() => setModal(null)}>
            <input className="hw-input" id="cls-name" placeholder="Class name" />
            <button type="button" className="hw-btn p" style={{ marginTop: 12 }} onClick={async () => {
              const name = (document.getElementById('cls-name') as HTMLInputElement).value.trim();
              if (!name) return;
              await createClass.run({ name });
              classes.refetch();
              setModal(null);
            }}>Create</button>
          </Modal>
          <Modal open={modal?.kind === 'bulk'} title="Paste students" onClose={() => setModal(null)}>
            <p className="hw-meta">One per line: Name or Name, email</p>
            <textarea className="hw-ta" value={bulkPaste} onChange={(e) => setBulkPaste(e.target.value)} />
            <button type="button" className="hw-btn p" onClick={async () => {
              const cid = modal?.data;
              for (const line of bulkPaste.split('\n').map((l) => l.trim()).filter(Boolean)) {
                const [name, email] = line.split(',').map((x) => x.trim());
                if (name) await addStudent.run({ class_id: cid, name, email: email || null });
              }
              setBulkPaste('');
              classStudents.refetch();
              setModal(null);
            }}>Add all</button>
          </Modal>
        </div>
      </div>
    );
  }

  if (assignmentId && seg[2] === 'grade' && gradeStudentId) {
    const row = gradeDetail.rows[0];
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-wrap">
          <Link to={`/assignment/${assignmentId}/students`}>← Students</Link>
          <div className="hw-split" style={{ marginTop: 16 }}>
            <div>
              {gradeList.rows.map((s: any) => (
                <Link key={s.student_id} to={`/assignment/${assignmentId}/grade/${s.student_id}`} className="hw-card" style={{ display: 'block', textDecoration: 'none', color: 'inherit', opacity: s.student_id === gradeStudentId ? 1 : 0.75 }}>
                  <strong>{s.name}</strong>
                  <div className="hw-pill">{s.status}</div>
                </Link>
              ))}
            </div>
            <div>
              <h2>{row?.student_name}</h2>
              {answers.map((an: any) => (
                <GradeAnswer key={an.question_id} an={an} submissionId={row?.submission_id} saveGrade={saveGrade} />
              ))}
              <textarea className="hw-ta" placeholder="Overall feedback" defaultValue={row?.submission_feedback}
                onBlur={(e) => row?.submission_id && saveSubGrade.run({ id: row.submission_id, feedback: e.target.value })} />
              <button type="button" className="hw-btn p" style={{ marginTop: 12 }} onClick={async () => {
                const total = answers.reduce((s: number, x: any) => s + (Number(x.score) || 0), 0);
                await saveSubGrade.run({ id: row.submission_id, status: 'graded', total_score: total });
                toast('Saved');
                gradeList.refetch();
              }}>Save grades</button>
              <button type="button" className="hw-btn s" style={{ marginLeft: 8 }} onClick={() => updateAsg.run({ id: assignmentId, grades_released: true })}>Release grades</button>
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (assignmentId && seg[2] === 'students') {
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-wrap">
          <div className="hw-nav">
            <Link to="/">← Home</Link>
            <Link to={`/assignment/${assignmentId}/edit`}>Builder</Link>
          </div>
          <h1>Students</h1>
          <table className="hw-table">
            <thead><tr><th>Student</th><th>Status</th><th>Last opened</th><th /></tr></thead>
            <tbody>
              {studentsTab.rows.map((r: any) => (
                <tr key={r.student_id}>
                  <td>{r.name}</td>
                  <td><span className="hw-pill">{r.status}</span></td>
                  <td>{r.last_opened_at ? dayjs(r.last_opened_at).format('D MMM HH:mm') : '—'}</td>
                  <td className="hw-row">
                    <button type="button" className="hw-btn s" onClick={() => setModal({ kind: 'copy-link', data: r })}>Copy new link</button>
                    {r.link_id && <button type="button" className="hw-btn ghost" onClick={() => revokeLink.run({ id: r.link_id, revoked_at: new Date().toISOString() }).then(() => studentsTab.refetch())}>Revoke</button>}
                    {r.submission_id && <Link to={`/assignment/${assignmentId}/grade/${r.student_id}`} className="hw-btn s">Grade</Link>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <button type="button" className="hw-btn s" style={{ marginTop: 12 }} onClick={() => setModal({ kind: 'copy-all' })}>Copy all links</button>
          <Modal open={modal?.kind === 'copy-link'} title="Copy new link?" onClose={() => setModal(null)}>
            <p>This revokes any previous link for this student.</p>
            <button type="button" className="hw-btn p" onClick={async () => {
              const r = modal?.data;
              await regenerateLink(assignmentId!, r.student_id, r.link_id);
              setModal(null);
            }}>Generate & copy</button>
          </Modal>
          <Modal open={modal?.kind === 'copy-all'} title="Regenerate all links?" onClose={() => setModal(null)}>
            <p>Creates a new link for every student and downloads a CSV.</p>
            <button type="button" className="hw-btn p" onClick={async () => {
              const lines = ['name,url'];
              for (const r of studentsTab.rows) {
                const url = await regenerateLink(assignmentId!, r.student_id, r.link_id);
                lines.push(`"${r.name}","${url}"`);
              }
              const blob = new Blob([lines.join('\n')], { type: 'text/csv' });
              const a = document.createElement('a');
              a.href = URL.createObjectURL(blob);
              a.download = 'homework-links.csv';
              a.click();
              setModal(null);
            }}>Confirm</button>
          </Modal>
        </div>
      </div>
    );
  }

  if (assignmentId && seg[2] === 'edit') {
    const a = edit.rows[0];
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-wrap">
          <div className="hw-nav">
            <Link to="/">← Home</Link>
            <Link to={`/assignment/${assignmentId}/students`}>Students</Link>
          </div>
          <input className="hw-input" value={a?.title || ''} onChange={(e) => updateAsg.run({ id: assignmentId, title: e.target.value })} />
          <textarea className="hw-ta" style={{ marginTop: 8 }} value={a?.instructions_md || ''} onChange={(e) => updateAsg.run({ id: assignmentId, instructions_md: e.target.value })} />
          <input className="hw-input" type="datetime-local" style={{ marginTop: 8 }} value={a?.due_at ? dayjs(a.due_at).format('YYYY-MM-DDTHH:mm') : ''}
            onChange={(e) => updateAsg.run({ id: assignmentId, due_at: new Date(e.target.value).toISOString() })} />
          <div className="hw-row" style={{ marginTop: 12 }}>
            <button type="button" className="hw-btn s" onClick={() => setPreview((p) => !p)}>{preview ? 'Hide preview' : 'Preview'}</button>
            <button type="button" className="hw-btn p" onClick={() => updateAsg.run({ id: assignmentId, status: 'published' }).then(() => toast('Published'))}>Publish</button>
          </div>
          {questions.map((q: any, i: number) => (
            <div key={q.id} className="hw-q" draggable onDragStart={() => setDragId(q.id)} onDragOver={(e) => e.preventDefault()}
              onDrop={() => { if (dragId) updQ.run({ id: dragId, position: i }); setDragId(null); }}>
              <div className="hw-row">
                <select className="hw-select" style={{ maxWidth: 160 }} value={q.kind} onChange={(e) => updQ.run({ id: q.id, kind: e.target.value }).then(() => edit.refetch())}>
                  {['text', 'long_text', 'audio', 'single_choice', 'multi_choice'].map((k) => <option key={k} value={k}>{k}</option>)}
                </select>
                <input className="hw-input" style={{ maxWidth: 80 }} type="number" value={q.points || 1} onChange={(e) => updQ.run({ id: q.id, points: Number(e.target.value) })} />
                {q.kind === 'audio' && <input className="hw-input" style={{ maxWidth: 100 }} type="number" value={q.audio_time_limit_s || 60} onChange={(e) => updQ.run({ id: q.id, audio_time_limit_s: Number(e.target.value) })} />}
                <button type="button" className="hw-btn ghost" onClick={() => delQ.run({ id: q.id }).then(() => edit.refetch())}>Delete</button>
              </div>
              <textarea className="hw-ta" value={q.prompt_md || ''} onChange={(e) => updQ.run({ id: q.id, prompt_md: e.target.value })} onBlur={() => edit.refetch()} />
            </div>
          ))}
          <button type="button" className="hw-btn p" onClick={async () => {
            await addQ.run({ assignment_id: assignmentId, position: questions.length, kind: 'text', prompt_md: 'New question', required: true, points: 1 });
            edit.refetch();
          }}>Add question</button>
        </div>
      </div>
    );
  }

  return (
    <div className={root}><style>{css}</style>
      <div className="hw-wrap">
        <div className="hw-row" style={{ justifyContent: 'space-between' }}>
          <h1 style={{ margin: 0 }}>Homework</h1>
          <div className="hw-row">
            <Link to="/classes" className="hw-btn s">Classes</Link>
            <button type="button" className="hw-btn p" onClick={() => setModal({ kind: 'new-asg' })}>New assignment</button>
          </div>
        </div>
        <div className="hw-tabs">
          {(['draft', 'active', 'closed'] as const).map((t) => (
            <button key={t} type="button" className={`hw-tab${tab === t ? ' on' : ''}`} onClick={() => setTab(t)}>{t === 'draft' ? 'Drafts' : t === 'active' ? 'Active' : 'Closed'}</button>
          ))}
        </div>
        <div className="hw-grid">
          {filteredHome.map((r: any) => (
            <div key={r.id} className="hw-card" onClick={() => navigateApp(`/assignment/${r.id}/edit`)}>
              <strong>{r.title}</strong>
              <div className="hw-meta">{r.class_name} · Due {dayjs(r.due_at).format('D MMM YYYY')}</div>
              <div className="hw-meta">{r.submitted || 0}/{r.assigned || 0} submitted</div>
              <div className="hw-bar"><i style={{ width: `${r.assigned ? (100 * (r.submitted || 0) / r.assigned) : 0}%` }} /></div>
            </div>
          ))}
        </div>
        <Modal open={modal?.kind === 'new-asg'} title="New assignment" onClose={() => setModal(null)}>
          <select className="hw-select" id="asg-class">
            {classes.rows.map((c: any) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
          <input className="hw-input" id="asg-title" placeholder="Title" style={{ marginTop: 8 }} />
          <input className="hw-input" id="asg-due" type="datetime-local" style={{ marginTop: 8 }} />
          <button type="button" className="hw-btn p" style={{ marginTop: 12 }} onClick={async () => {
            const class_id = (document.getElementById('asg-class') as HTMLSelectElement).value;
            const title = (document.getElementById('asg-title') as HTMLInputElement).value.trim();
            const due = (document.getElementById('asg-due') as HTMLInputElement).value;
            if (!class_id || !title || !due) return;
            const res = await createAsg.run({ class_id, title, due_at: new Date(due).toISOString(), instructions_md: '' });
            home.refetch();
            setModal(null);
            const id = (res as any)?.id || (res as any)?.rows?.[0]?.id;
            if (id) navigateApp(`/assignment/${id}/edit`);
          }}>Create</button>
        </Modal>
      </div>
    </div>
  );
}

function GradeAnswer({ an, submissionId, saveGrade }: { an: any; submissionId: string; saveGrade: any }) {
  const [url, setUrl] = useState('');
  useEffect(() => { if (an.file_id) import('@meadow/sdk').then((m) => m.filePlayUrl(an.file_id).then(setUrl)); }, [an.file_id]);
  return (
    <div className="hw-q">
      <div>{an.prompt_md}</div>
      {(an.kind === 'text' || an.kind === 'long_text') && <div style={{ marginTop: 6 }}>{an.text_value}</div>}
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
