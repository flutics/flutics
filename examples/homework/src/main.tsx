import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import dayjs from 'dayjs';
import { action, filePlayUrl, toast, uploadFile, useQuery, useTheme } from '@meadow/sdk';

const SAVE = 'homework-teacher.student_save_answer';
const SUBMIT = 'homework-teacher.student_submit';
const ENSURE = 'homework-teacher.student_ensure_submission';

const css = `
.hw-st { --ink:#0f172a; --muted:#64748b; --line:#e2e8f0; --card:#fff; --bg:linear-gradient(165deg,#eef2ff 0%,#f8fafc 45%,#fff 100%);
  --brand:#4f46e5; font-family:"DM Sans",ui-sans-serif,system-ui,sans-serif; color:var(--ink); min-height:100vh; background:var(--bg); }
.hw-st.dark { --ink:#f1f5f9; --muted:#94a3b8; --line:#334155; --card:#1e293b;
  --bg:linear-gradient(165deg,#1e1b4b 0%,#0f172a 50%,#0b0f14 100%); }
.hw-st.dark .hw-btn.s { background:#1e293b; color:var(--ink); border-color:var(--line); }
.hw-st.dark .hw-textarea { background:#0f172a; color:var(--ink); }
.hw-st.dark .hw-bar { background:#334155; }
.hw-st.dark .hw-rec svg circle:first-child { stroke:#334155; }
.hw-in { max-width:520px; margin:0 auto; padding:20px 16px 56px; }
.hw-card { background:var(--card); border-radius:20px; padding:22px; border:1px solid var(--line); box-shadow:0 12px 40px rgba(79,70,229,.08); }
.hw-h { font-size:1.6rem; font-weight:800; margin:0 0 6px; letter-spacing:-.03em; }
.hw-sub { color:var(--muted); font-size:.95rem; margin-bottom:16px; }
.hw-bar { height:6px; background:#e2e8f0; border-radius:999px; overflow:hidden; margin:14px 0 20px; }
.hw-bar>i { display:block; height:100%; background:var(--brand); border-radius:999px; transition:width .25s; }
.hw-btn { width:100%; border:none; border-radius:12px; padding:14px; font-weight:700; font-size:1rem; cursor:pointer; font:inherit; }
.hw-btn.p { background:var(--brand); color:#fff; }
.hw-btn.s { background:#fff; border:1px solid var(--line); color:var(--ink); margin-top:10px; }
.hw-textarea { width:100%; border:1px solid var(--line); border-radius:12px; padding:12px; font:inherit; min-height:100px; box-sizing:border-box; }
.hw-rec-wrap { display:flex; justify-content:center; margin:20px 0; }
.hw-rec { position:relative; width:120px; height:120px; }
.hw-rec svg { position:absolute; inset:0; transform:rotate(-90deg); }
.hw-rec button { position:absolute; inset:18px; border-radius:50%; border:none; background:var(--brand); color:#fff; font-weight:800; font-size:1.1rem; cursor:pointer; }
.hw-rec button.rec { background:#dc2626; }
.hw-err { color:#dc2626; font-size:.875rem; margin-top:8px; }
.hw-success { text-align:center; padding:12px 0; }
.hw-success svg { width:56px; height:56px; color:var(--brand); }
`;

function pickMime() {
  const types = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg;codecs=opus', 'audio/ogg'];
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
      mr.ondataavailable = (e) => {
        if (e.data && e.data.size > 0) chunks.current.push(e.data);
      };
      mr.onstop = () => {
        st.getTracks().forEach((t) => t.stop());
        const type = mime.current || mr.mimeType || 'audio/webm';
        const blob = new Blob(chunks.current, { type });
        if (blob.size > 0) onBlob(blob, type);
        else setErr('Recording was empty — try again.');
      };
      rec.current = mr;
      mr.start(250);
      setRecording(true);
      setLeft(limitSec);
      timer.current = window.setInterval(() => {
        setLeft((x) => {
          if (x <= 1) {
            stop();
            return 0;
          }
          return x - 1;
        });
      }, 1000);
    } catch {
      setErr('Microphone access is required.');
    }
  }, [limitSec, onBlob, stop]);

  useEffect(() => () => {
    if (timer.current) window.clearInterval(timer.current);
    stream.current?.getTracks().forEach((t) => t.stop());
  }, []);

  const progress = limitSec ? (limitSec - left) / limitSec : 0;
  return { recording, left, limitSec, err, start, stop, progress };
}

function RingRecorder({ limitSec, onRecorded, uploading }: { limitSec: number; onRecorded: (b: Blob, mime: string) => void; uploading: boolean }) {
  const { recording, left, err, start, stop, progress, limitSec: lim } = useRecorder(limitSec, onRecorded);
  const r = 52;
  const c = 2 * Math.PI * r;
  const offset = c * (1 - progress);

  return (
    <div className="hw-rec-wrap">
      <div className="hw-rec">
        <svg viewBox="0 0 120 120" aria-hidden>
          <circle cx="60" cy="60" r={r} stroke="#e2e8f0" strokeWidth={6} fill="none" />
          <circle cx="60" cy="60" r={r} stroke="var(--brand)" strokeWidth={6} fill="none" strokeLinecap="round" strokeDasharray={c} strokeDashoffset={recording ? offset : c} />
        </svg>
        <button type="button" className={recording ? 'rec' : ''} disabled={uploading} onClick={recording ? stop : start} aria-label={recording ? 'Stop' : 'Record'}>
          {recording ? `${left}s` : '●'}
        </button>
      </div>
      {err && <div className="hw-err">{err}</div>}
      {!recording && <div className="hw-sub" style={{ textAlign: 'center' }}>Up to {lim}s</div>}
    </div>
  );
}

type Screen = 'welcome' | 'question' | 'review' | 'done';

export default function HomeworkApp() {
  const dark = useTheme() === 'dark';
  const rootCls = dark ? 'hw-st dark' : 'hw-st';
  const { rows: ctxRows, loading: ctxLoading, refetch: refetchCtx } = useQuery('context', {});
  const { rows: qRows, refetch: refetchQ } = useQuery('questions', {});
  const ctx = ctxRows[0];
  const questions = qRows || [];
  const [screen, setScreen] = useState<Screen>('welcome');
  const [idx, setIdx] = useState(0);
  const [text, setText] = useState('');
  const [uploading, setUploading] = useState(false);
  const [ensuring, setEnsuring] = useState(false);

  const submitted = ctx?.status === 'submitted' || ctx?.status === 'graded';
  const showGrades = !!ctx?.grades_released && submitted;
  const submissionId = ctx?.submission_id;
  const q = questions[idx];
  const progressPct = questions.length ? Math.round(((screen === 'question' ? idx + 1 : questions.length) / questions.length) * 100) : 0;

  useEffect(() => {
    if (submitted) setScreen('done');
  }, [submitted]);

  useEffect(() => {
    if (q?.text_value) setText(q.text_value);
    else setText('');
  }, [q?.id, q?.text_value]);

  const ensureSubmission = async () => {
    if (!ctx?.link_id || submissionId || submitted) return submissionId;
    setEnsuring(true);
    try {
      await action(ENSURE, { link_id: ctx.link_id, assignment_id: ctx.assignment_id, status: 'in_progress' });
      await refetchCtx();
    } finally {
      setEnsuring(false);
    }
    return ctx?.submission_id;
  };

  const begin = async () => {
    await ensureSubmission();
    setScreen(questions.length ? 'question' : 'welcome');
    if (questions.length) setScreen('question');
  };

  const saveText = async () => {
    let sid = submissionId;
    if (!sid) sid = await ensureSubmission();
    if (!sid || !q) return;
    await action(SAVE, { submission_id: sid, question_id: q.id, text_value: text });
    refetchQ();
  };

  const saveAudio = async (blob: Blob, mime: string) => {
    let sid = submissionId;
    if (!sid) sid = await ensureSubmission();
    if (!sid || !q) return;
    setUploading(true);
    try {
      const up = await uploadFile(SAVE, 'audio_file_id', blob, mime);
      await action(SAVE, { submission_id: sid, question_id: q.id, audio_file_id: up.id });
      await refetchQ();
      toast('Answer saved');
    } catch (e: any) {
      toast(e.message || 'Upload failed', 'error');
    } finally {
      setUploading(false);
    }
  };

  const submitAll = async () => {
    const sid = submissionId || await ensureSubmission();
    if (!sid) return;
    await action(SUBMIT, { id: sid, status: 'submitted', submitted_at: new Date().toISOString() });
    await refetchCtx();
    setScreen('done');
    toast('Submitted');
  };

  const due = ctx?.due_at ? dayjs(ctx.due_at).format('D MMM YYYY, HH:mm') : '';

  if (ctxLoading) return <div className={rootCls}><style>{css}</style><div className="hw-in">Loading…</div></div>;
  if (!ctx?.assignment_id) {
    return (
      <div className={rootCls}><style>{css}</style>
        <div className="hw-in"><div className="hw-card"><h1 className="hw-h">Link not found</h1><p className="hw-sub">This link may be expired or revoked.</p></div></div>
      </div>
    );
  }

  if (screen === 'done' || submitted) {
    return (
      <div className={rootCls}><style>{css}</style>
        <div className="hw-in">
          <div className="hw-card hw-success">
            <div className="hw-success">✓</div>
            <h1 className="hw-h">Already submitted</h1>
            <p className="hw-sub">{ctx.submitted_at ? dayjs(ctx.submitted_at).format('D MMM YYYY, HH:mm') : ''}</p>
            {showGrades && <p style={{ fontSize: '1.1rem' }}>Score: <strong>{ctx.total_score ?? '—'}</strong></p>}
            {questions.map((item: any) => (
              <div key={item.id} style={{ marginTop: 16, textAlign: 'left' }}>
                <strong>{item.prompt_md}</strong>
                {item.kind === 'text' && <div className="hw-sub">{item.text_value}</div>}
                {item.kind === 'audio' && item.audio_file_id && <Playback id={item.audio_file_id} />}
                {showGrades && item.feedback && <div className="hw-sub">{item.feedback}{item.score != null ? ` (${item.score})` : ''}</div>}
              </div>
            ))}
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className={rootCls}><style>{css}</style>
      <div className="hw-in">
        {screen !== 'welcome' && (
          <div className="hw-bar"><i style={{ width: `${progressPct}%` }} /></div>
        )}
        {screen === 'welcome' && (
          <div className="hw-card">
            <h1 className="hw-h">{ctx.title}</h1>
            <p className="hw-sub">{ctx.teacher_name} · Due {due}</p>
            <p>{ctx.instructions_md}</p>
            <p className="hw-sub">{ctx.question_count ?? questions.length} questions</p>
            <button type="button" className="hw-btn p" disabled={ensuring} onClick={begin}>{ensuring ? 'Starting…' : 'Start'}</button>
          </div>
        )}
        {screen === 'question' && q && (
          <div className="hw-card">
            <p className="hw-sub">Question {idx + 1} of {questions.length}</p>
            <p style={{ fontSize: '1.05rem', fontWeight: 600 }}>{q.prompt_md}</p>
            {q.kind === 'text' ? (
              <textarea className="hw-textarea" value={text} onChange={(e) => setText(e.target.value)} onBlur={saveText} />
            ) : (
              <RingRecorder limitSec={q.audio_limit_sec || 30} onRecorded={saveAudio} uploading={uploading} />
            )}
            <div style={{ display: 'flex', gap: 8, marginTop: 16 }}>
              <button type="button" className="hw-btn s" style={{ flex: 1, margin: 0 }} disabled={idx === 0} onClick={() => setIdx((i) => i - 1)}>Back</button>
              {idx < questions.length - 1 ? (
                <button type="button" className="hw-btn p" style={{ flex: 1 }} onClick={async () => { if (q.kind === 'text') await saveText(); setIdx((i) => i + 1); }}>Next</button>
              ) : (
                <button type="button" className="hw-btn p" style={{ flex: 1 }} onClick={() => setScreen('review')}>Review</button>
              )}
            </div>
          </div>
        )}
        {screen === 'review' && (
          <div className="hw-card">
            <h2 className="hw-h" style={{ fontSize: '1.25rem' }}>Review</h2>
            {questions.map((item: any, i: number) => (
              <div key={item.id} style={{ marginBottom: 12 }}>
                <strong>{i + 1}. {item.prompt_md}</strong>
                <div className="hw-sub">{item.kind === 'text' ? (item.text_value || '—') : (item.audio_file_id ? 'Audio recorded' : 'No recording yet')}</div>
              </div>
            ))}
            <button type="button" className="hw-btn p" onClick={submitAll}>Submit</button>
            <button type="button" className="hw-btn s" onClick={() => setScreen('question')}>Back to questions</button>
          </div>
        )}
      </div>
    </div>
  );
}

function Playback({ id }: { id: string }) {
  const [url, setUrl] = useState('');
  useEffect(() => { filePlayUrl(id).then(setUrl).catch(() => {}); }, [id]);
  if (!url) return null;
  return <audio controls src={url} style={{ width: '100%', marginTop: 8 }} />;
}
