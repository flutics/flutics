import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import dayjs from 'dayjs';
import { action, filePlayUrl, toast, uploadFile, useQuery, useTheme } from '@meadow/sdk';

const START = 'homework-teacher.start_submission';
const SAVE = 'homework-teacher.save_answer';
const SUBMIT = 'homework-teacher.submit';
const TOUCH = 'homework-teacher.touch_link';

const css = `
.hw { --bg:#f4f5f7; --card:#fff; --ink:#111827; --muted:#6b7280; --line:#e5e7eb; --accent:#6366f1; --accent2:#4f46e5;
  font-family: Inter, ui-sans-serif, system-ui, sans-serif; color:var(--ink); background:var(--bg); min-height:100vh; }
.hw.dark { --bg:#0d0f12; --card:#171a21; --ink:#f3f4f6; --muted:#9ca3af; --line:#2a2f3a; }
.hw-in { max-width:480px; margin:0 auto; padding:16px 16px 48px; }
.hw-card { background:var(--card); border-radius:12px; padding:20px; border:1px solid var(--line); box-shadow:0 8px 30px rgba(0,0,0,.06); }
.hw-h { font-size:1.5rem; font-weight:700; margin:0 0 8px; letter-spacing:-.02em; }
.hw-sub { color:var(--muted); font-size:.9rem; margin-bottom:12px; }
.hw-bar { height:5px; background:var(--line); border-radius:99px; overflow:hidden; margin:12px 0 20px; }
.hw-bar>i { display:block; height:100%; background:var(--accent); transition:width .2s; }
.hw-btn { width:100%; border:none; border-radius:12px; padding:14px; font-weight:600; font-size:1rem; cursor:pointer; font:inherit; }
.hw-btn.p { background:var(--accent); color:#fff; }
.hw-btn.s { background:transparent; border:1px solid var(--line); color:var(--ink); margin-top:8px; }
.hw-row { display:flex; gap:8px; margin-top:16px; }
.hw-row .hw-btn { flex:1; margin:0; }
.hw-ta { width:100%; border:1px solid var(--line); border-radius:12px; padding:12px; font:inherit; resize:none; min-height:48px; box-sizing:border-box; background:var(--card); color:var(--ink); }
.hw-opt { display:block; width:100%; text-align:left; padding:14px; margin-bottom:8px; border-radius:12px; border:2px solid var(--line); background:var(--card); color:var(--ink); font:inherit; cursor:pointer; }
.hw-opt.on { border-color:var(--accent); background:rgba(99,102,241,.08); }
.hw-rec { position:relative; width:132px; height:132px; margin:24px auto; }
.hw-rec svg { position:absolute; inset:0; transform:rotate(-90deg); }
.hw-rec button { position:absolute; inset:22px; border-radius:50%; border:none; background:var(--accent); color:#fff; font-weight:700; font-size:1rem; cursor:pointer; }
.hw-rec button.rec { background:#dc2626; }
.hw-tick { color:#059669; font-size:.85rem; margin-left:8px; }
.hw-err { color:#dc2626; font-size:.875rem; margin-top:8px; }
.hw-miss { color:#dc2626; font-size:.8rem; }
`;

function pickMime() {
  const types = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg'];
  for (const t of types) {
    if (typeof MediaRecorder !== 'undefined' && MediaRecorder.isTypeSupported(t)) return t;
  }
  return '';
}

function useRecorder(limitSec: number, onBlob: (b: Blob, mime: string) => void) {
  const [recording, setRecording] = useState(false);
  const [left, setLeft] = useState(limitSec);
  const [err, setErr] = useState('');
  const rec = useRef<MediaRecorder | null>(null);
  const stream = useRef<MediaStream | null>(null);
  const chunks = useRef<BlobPart[]>([]);
  const timer = useRef<number>();
  const mime = useRef('');

  const stop = useCallback(() => {
    if (timer.current) window.clearInterval(timer.current);
    const mr = rec.current;
    if (mr && mr.state !== 'inactive') {
      try { mr.requestData(); } catch { /* noop */ }
      mr.stop();
    }
    setRecording(false);
  }, []);

  const start = useCallback(async () => {
    setErr('');
    chunks.current = [];
    try {
      const st = await navigator.mediaDevices.getUserMedia({ audio: true });
      stream.current = st;
      const mt = pickMime();
      mime.current = mt || 'audio/webm';
      const mr = mt ? new MediaRecorder(st, { mimeType: mt }) : new MediaRecorder(st);
      mr.ondataavailable = (e) => { if (e.data?.size) chunks.current.push(e.data); };
      mr.onstop = () => {
        st.getTracks().forEach((t) => t.stop());
        const type = mime.current || mr.mimeType || 'audio/webm';
        const blob = new Blob(chunks.current, { type });
        if (blob.size > 0) onBlob(blob, type);
        else setErr('Recording was empty.');
      };
      rec.current = mr;
      mr.start(200);
      setRecording(true);
      setLeft(limitSec);
      timer.current = window.setInterval(() => {
        setLeft((x) => {
          if (x <= 1) { stop(); return 0; }
          return x - 1;
        });
      }, 1000);
    } catch {
      setErr('Microphone access is required to record.');
    }
  }, [limitSec, onBlob, stop]);

  useEffect(() => () => {
    if (timer.current) window.clearInterval(timer.current);
    stream.current?.getTracks().forEach((t) => t.stop());
  }, []);

  const progress = limitSec ? (limitSec - left) / limitSec : 0;
  return { recording, left, err, start, stop, progress, limitSec };
}

type Screen = 'welcome' | 'q' | 'review' | 'done';

function parseOptions(raw: unknown): string[] {
  if (Array.isArray(raw)) return raw.map(String);
  if (typeof raw === 'string') {
    try { const j = JSON.parse(raw); return Array.isArray(j) ? j.map(String) : []; } catch { return []; }
  }
  return [];
}

export default function HomeworkApp() {
  const theme = useTheme();
  const dark = theme === 'dark' || (theme !== 'light' && typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches);
  const root = dark ? 'hw dark' : 'hw';
  const { rows: ctxRows, loading, refetch: refetchCtx } = useQuery('context', {});
  const { rows: questions, refetch: refetchQ } = useQuery('questions', {});
  const ctx = ctxRows[0];
  const [screen, setScreen] = useState<Screen>('welcome');
  const [idx, setIdx] = useState(0);
  const [text, setText] = useState('');
  const [choice, setChoice] = useState<string[]>([]);
  const [saved, setSaved] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [confirmSubmit, setConfirmSubmit] = useState(false);

  const q = questions[idx];
  const submitted = ctx?.submission_status === 'submitted' || ctx?.submission_status === 'graded';
  const closed = ctx?.assignment_status === 'closed';
  const showGrades = !!ctx?.grades_released && submitted;
  const progressPct = questions.length ? Math.round(((screen === 'q' ? idx + 1 : questions.length) / questions.length) * 100) : 0;
  const estMin = Math.max(1, Math.ceil((questions.length || 1) * 1.5));

  useEffect(() => {
    if (ctx?.link_id && !submitted) {
      action(TOUCH, { id: ctx.link_id, last_opened_at: new Date().toISOString() }).catch(() => {});
    }
  }, [ctx?.link_id, submitted]);

  useEffect(() => {
    if (submitted) setScreen('done');
  }, [submitted]);

  useEffect(() => {
    if (!q) return;
    setText(q.text_value || '');
    const cv = q.choice_value;
    if (Array.isArray(cv)) setChoice(cv.map(String));
    else if (typeof cv === 'string') {
      try { const j = JSON.parse(cv); setChoice(Array.isArray(j) ? j.map(String) : cv ? [cv] : []); } catch { setChoice(cv ? [cv] : []); }
    } else setChoice([]);
    setSaved(false);
  }, [q?.id]);

  const ensureSubmission = async () => {
    if (!ctx?.assignment_id || !ctx?.student_id || ctx?.submission_id || submitted) return ctx?.submission_id;
    await action(START, {
      assignment_id: ctx.assignment_id,
      student_id: ctx.student_id,
      status: 'in_progress',
      started_at: new Date().toISOString(),
    });
    await refetchCtx();
    return ctx?.submission_id;
  };

  const saveCurrent = async () => {
    const sid = ctx?.submission_id || await ensureSubmission();
    if (!sid || !q) return;
    const args: Record<string, unknown> = { submission_id: sid, question_id: q.id };
    if (q.kind === 'text' || q.kind === 'long_text') args.text_value = text;
    else if (q.kind === 'single_choice') args.choice_value = choice[0] || null;
    else if (q.kind === 'multi_choice') args.choice_value = choice;
    await action(SAVE, args);
    setSaved(true);
    refetchQ();
  };

  const saveAudio = async (blob: Blob, mime: string) => {
    const sid = ctx?.submission_id || await ensureSubmission();
    if (!sid || !q) return;
    setUploading(true);
    try {
      const up = await uploadFile(SAVE, 'file_id', blob, mime);
      await action(SAVE, { submission_id: sid, question_id: q.id, file_id: up.id });
      setSaved(true);
      await refetchQ();
    } catch (e: any) {
      toast(e.message || 'Upload failed', 'error');
    } finally {
      setUploading(false);
    }
  };

  const submitAll = async () => {
    const sid = ctx?.submission_id || await ensureSubmission();
    if (!sid) return;
    await action(SUBMIT, { id: sid, status: 'submitted', submitted_at: new Date().toISOString() });
    setConfirmSubmit(false);
    setScreen('done');
    refetchCtx();
    toast('Submitted');
  };

  const missingRequired = useMemo(() => questions.filter((item: any) => {
    if (!item.required) return false;
    if (item.kind === 'text' || item.kind === 'long_text') return !item.text_value?.trim();
    if (item.kind === 'audio') return !item.file_id;
    if (item.kind === 'single_choice') return !item.choice_value;
    if (item.kind === 'multi_choice') {
      const cv = item.choice_value;
      return !cv || (Array.isArray(cv) && cv.length === 0);
    }
    return false;
  }), [questions]);

  if (loading) return <div className={root}><style>{css}</style><div className="hw-in">Loading…</div></div>;
  if (!ctx?.assignment_id) {
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-in"><div className="hw-card"><h1 className="hw-h">Link not found</h1><p className="hw-sub">This link may be invalid or revoked. Ask your teacher for a new link.</p></div></div>
      </div>
    );
  }
  if (ctx.assignment_status === 'draft') {
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-in"><div className="hw-card"><h1 className="hw-h">Not available yet</h1><p className="hw-sub">This assignment has not been published.</p></div></div>
      </div>
    );
  }
  if (closed && !submitted) {
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-in"><div className="hw-card"><h1 className="hw-h">Assignment closed</h1><p className="hw-sub">Submissions are no longer accepted.</p></div></div>
      </div>
    );
  }

  const due = ctx.due_at ? dayjs(ctx.due_at).format('D MMM YYYY, HH:mm') : '';

  if (screen === 'done' || submitted) {
    return (
      <div className={root}><style>{css}</style>
        <div className="hw-in">
          <div className="hw-card">
            <h1 className="hw-h">Already submitted</h1>
            <p className="hw-sub">{ctx.submitted_at ? dayjs(ctx.submitted_at).format('D MMM YYYY, HH:mm') : ''}</p>
            {showGrades && <p>Score: <strong>{ctx.total_score ?? '—'}</strong></p>}
            {showGrades && ctx.submission_feedback && <p className="hw-sub">{ctx.submission_feedback}</p>}
            {questions.map((item: any) => (
              <div key={item.id} style={{ marginTop: 16, borderTop: `1px solid var(--line)`, paddingTop: 12 }}>
                <strong>{item.prompt_md}</strong>
                {item.kind === 'audio' && item.file_id && <AudioPlay id={item.file_id} />}
                {(item.kind === 'text' || item.kind === 'long_text') && <div className="hw-sub">{item.text_value}</div>}
                {showGrades && item.feedback && <div className="hw-sub">{item.feedback}{item.score != null ? ` (${item.score})` : ''}</div>}
              </div>
            ))}
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className={root}><style>{css}</style>
      <div className="hw-in">
        {screen !== 'welcome' && <div className="hw-bar"><i style={{ width: `${progressPct}%` }} /></div>}

        {screen === 'welcome' && (
          <div className="hw-card">
            <h1 className="hw-h">{ctx.title}</h1>
            <p className="hw-sub">{ctx.teacher_name} · Due {due}</p>
            <p>{ctx.instructions_md}</p>
            <p className="hw-sub">{ctx.question_count ?? questions.length} questions · ~{estMin} min</p>
            <button type="button" className="hw-btn p" onClick={async () => { await ensureSubmission(); setScreen(questions.length ? 'q' : 'welcome'); if (questions.length) setScreen('q'); }}>Start</button>
          </div>
        )}

        {screen === 'q' && q && (
          <div className="hw-card">
            <p className="hw-sub">Question {idx + 1} of {questions.length}{saved && <span className="hw-tick">Saved</span>}</p>
            <p style={{ fontWeight: 600, marginBottom: 12 }}>{q.prompt_md}</p>
            {(q.kind === 'text' || q.kind === 'long_text') && (
              <textarea className="hw-ta" rows={q.kind === 'long_text' ? 6 : 2} value={text} onChange={(e) => { setText(e.target.value); setSaved(false); }} onBlur={() => saveCurrent()} />
            )}
            {q.kind === 'single_choice' && parseOptions(q.options).map((opt) => (
              <button key={opt} type="button" className={`hw-opt${choice[0] === opt ? ' on' : ''}`} onClick={() => { setChoice([opt]); saveCurrent(); }}>{opt}</button>
            ))}
            {q.kind === 'multi_choice' && parseOptions(q.options).map((opt) => (
              <button key={opt} type="button" className={`hw-opt${choice.includes(opt) ? ' on' : ''}`} onClick={() => {
                setChoice((c) => (c.includes(opt) ? c.filter((x) => x !== opt) : [...c, opt]));
                setTimeout(() => saveCurrent(), 0);
              }}>{opt}</button>
            ))}
            {q.kind === 'audio' && <AudioRecord limit={q.audio_time_limit_s || 60} uploading={uploading} onRecorded={saveAudio} fileId={q.file_id} />}
            <div className="hw-row">
              <button type="button" className="hw-btn s" disabled={idx === 0} onClick={() => setIdx((i) => i - 1)}>Back</button>
              {idx < questions.length - 1 ? (
                <button type="button" className="hw-btn p" onClick={async () => { await saveCurrent(); setIdx((i) => i + 1); }}>Next</button>
              ) : (
                <button type="button" className="hw-btn p" onClick={() => setScreen('review')}>Review</button>
              )}
            </div>
          </div>
        )}

        {screen === 'review' && (
          <div className="hw-card">
            <h2 className="hw-h" style={{ fontSize: '1.2rem' }}>Review</h2>
            {questions.map((item: any, i: number) => (
              <div key={item.id} style={{ marginBottom: 10 }}>
                <strong>{i + 1}. {item.prompt_md}</strong>
                {item.required && missingRequired.some((m: any) => m.id === item.id) && <div className="hw-miss">Required</div>}
                <div className="hw-sub">
                  {(item.kind === 'text' || item.kind === 'long_text') && (item.text_value || '—')}
                  {item.kind === 'audio' && (item.file_id ? 'Audio recorded' : 'Missing')}
                  {item.kind === 'single_choice' && (item.choice_value || '—')}
                </div>
              </div>
            ))}
            <button type="button" className="hw-btn p" onClick={() => setConfirmSubmit(true)}>Submit</button>
            <button type="button" className="hw-btn s" onClick={() => setScreen('q')}>Back</button>
          </div>
        )}

        {confirmSubmit && (
          <div className="hw-card" style={{ marginTop: 12 }}>
            <p>Submit your answers? You cannot edit after submitting.</p>
            <div className="hw-row">
              <button type="button" className="hw-btn s" onClick={() => setConfirmSubmit(false)}>Cancel</button>
              <button type="button" className="hw-btn p" onClick={submitAll}>Confirm</button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

function AudioRecord({ limit, uploading, onRecorded, fileId }: { limit: number; uploading: boolean; onRecorded: (b: Blob, m: string) => void; fileId?: string }) {
  const { recording, left, err, start, stop, progress, limitSec } = useRecorder(limit, onRecorded);
  const [playUrl, setPlayUrl] = useState('');
  useEffect(() => { if (fileId) filePlayUrl(fileId).then(setPlayUrl).catch(() => {}); }, [fileId]);
  const r = 54; const c = 2 * Math.PI * r; const offset = c * (1 - progress);
  return (
    <div>
      <div className="hw-rec">
        <svg viewBox="0 0 132 132" aria-hidden>
          <circle cx="66" cy="66" r={r} stroke="var(--line)" strokeWidth={6} fill="none" />
          <circle cx="66" cy="66" r={r} stroke="var(--accent)" strokeWidth={6} fill="none" strokeLinecap="round" strokeDasharray={c} strokeDashoffset={recording ? offset : c} />
        </svg>
        <button type="button" className={recording ? 'rec' : ''} disabled={uploading} onClick={recording ? stop : start} aria-label="Record">
          {uploading ? '…' : recording ? `${left}s` : '●'}
        </button>
      </div>
      {err && <div className="hw-err">{err}</div>}
      {playUrl && <audio controls src={playUrl} style={{ width: '100%' }} />}
    </div>
  );
}

function AudioPlay({ id }: { id: string }) {
  const [url, setUrl] = useState('');
  useEffect(() => { filePlayUrl(id).then(setUrl).catch(() => {}); }, [id]);
  if (!url) return null;
  return <audio controls src={url} style={{ width: '100%', marginTop: 8 }} />;
}
