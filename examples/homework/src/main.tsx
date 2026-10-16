import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { App, Button, ConfigProvider, Input, Progress, Typography, theme as antTheme } from 'antd';
import { CheckCircleOutlined, ReloadOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { action, filePlayUrl, query, toast, uploadFile, usePrimaryColor, useQuery, useTheme } from '@meadow/sdk';

const SAVE = 'homework-teacher.student_save_answer';
const SUBMIT = 'homework-teacher.student_submit';
const ENSURE = 'homework-teacher.student_ensure_submission';

async function sha256hex(s: string) {
  const buf = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s));
  return [...new Uint8Array(buf)].map((b) => b.toString(16).padStart(2, '0')).join('');
}

function useMediaRecorder(limitSec: number, onDone: (blob: Blob) => void) {
  const [recording, setRecording] = useState(false);
  const [left, setLeft] = useState(limitSec);
  const [err, setErr] = useState('');
  const rec = useRef<MediaRecorder | null>(null);
  const chunks = useRef<BlobPart[]>([]);
  const timer = useRef<number>();

  const stop = useCallback(() => {
    if (timer.current) window.clearInterval(timer.current);
    rec.current?.state === 'recording' && rec.current.stop();
    setRecording(false);
  }, []);

  const start = useCallback(async () => {
    setErr('');
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      const mr = new MediaRecorder(stream, { mimeType: MediaRecorder.isTypeSupported('audio/webm') ? 'audio/webm' : 'audio/mp4' });
      chunks.current = [];
      mr.ondataavailable = (e) => e.data.size && chunks.current.push(e.data);
      mr.onstop = () => {
        stream.getTracks().forEach((t) => t.stop());
        const blob = new Blob(chunks.current, { type: mr.mimeType });
        onDone(blob);
      };
      rec.current = mr;
      mr.start(200);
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
      setErr('Microphone access is required to record your answer.');
    }
  }, [limitSec, onDone, stop]);

  return { recording, left, err, start, stop, limitSec };
}

function AudioAnswer({ q, submissionId, readOnly, onSaved }: any) {
  const [blob, setBlob] = useState<Blob | null>(null);
  const [url, setUrl] = useState('');
  const [uploading, setUploading] = useState(false);
  const { recording, left, err, start, stop, limitSec } = useMediaRecorder(q.audio_limit_sec || 30, setBlob);

  useEffect(() => {
    if (q.audio_file_id && !blob) {
      filePlayUrl(q.audio_file_id).then(setUrl).catch(() => {});
    }
  }, [q.audio_file_id, blob]);

  const save = async () => {
    if (!blob || !submissionId) return;
    setUploading(true);
    try {
      const up = await uploadFile(SAVE, 'audio_file_id', blob, blob.type);
      await action(SAVE, {
        submission_id: submissionId,
        question_id: q.id,
        audio_file_id: up.id,
        attempt_count: (q.attempt_count || 0) + 1,
      });
      onSaved();
      toast('Answer saved');
    } catch (e: any) {
      toast(e.message || 'Upload failed', 'error');
    } finally {
      setUploading(false);
    }
  };

  const pct = recording ? Math.round(((limitSec - left) / limitSec) * 100) : 0;

  return (
    <div className="hw-audio">
      {err && <Typography.Text type="danger">{err}</Typography.Text>}
      {readOnly && url && <audio controls src={url} style={{ width: '100%', marginTop: 12 }} />}
      {!readOnly && (
        <>
          <div style={{ display: 'flex', gap: 16, alignItems: 'center', marginTop: 16 }}>
            <Button
              type="primary"
              size="large"
              shape="circle"
              style={{ width: 72, height: 72 }}
              aria-label={recording ? 'Stop recording' : 'Start recording'}
              onClick={recording ? stop : start}
              loading={uploading}
            >
              {recording ? `${left}s` : '●'}
            </Button>
            <Progress type="circle" percent={pct} size={72} format={() => `${left}s`} />
          </div>
          {blob && (
            <div style={{ marginTop: 12, display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              <audio controls src={URL.createObjectURL(blob)} />
              <Button icon={<ReloadOutlined />} onClick={() => setBlob(null)}>Re-record</Button>
              <Button type="primary" onClick={save} loading={uploading}>Save answer</Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

export default function HomeworkApp() {
  const mode = useTheme();
  const primary = usePrimaryColor() || '#6366f1';
  const { rows: ctxRows, loading: ctxLoading, refetch: refetchCtx } = useQuery('context', {});
  const { rows: qRows, loading: qLoading, refetch: refetchQ } = useQuery('questions', {});
  const ctx = ctxRows[0];
  const questions = qRows || [];
  const [idx, setIdx] = useState(0);
  const [text, setText] = useState('');
  const [done, setDone] = useState(false);

  const readOnly = ctx?.status === 'submitted' || ctx?.status === 'graded';
  const showGrades = ctx?.grades_released && (ctx?.status === 'graded' || ctx?.status === 'submitted');
  const submissionId = ctx?.submission_id;
  const q = questions[idx];

  useEffect(() => {
    if (!ctx?.link_id || submissionId || readOnly) return;
    action(ENSURE, { link_id: ctx.link_id, assignment_id: ctx.assignment_id, status: 'in_progress' }).then(() => refetchCtx());
  }, [ctx, submissionId, readOnly, refetchCtx]);

  useEffect(() => {
    if (q?.text_value) setText(q.text_value);
    else setText('');
  }, [q?.id, q?.text_value]);

  const saveText = async () => {
    if (!submissionId || !q) return;
    await action(SAVE, { submission_id: submissionId, question_id: q.id, text_value: text });
    refetchQ();
    toast('Draft saved');
  };

  const submitAll = async () => {
    if (!submissionId) return;
    await action(SUBMIT, { id: submissionId, status: 'submitted', submitted_at: new Date().toISOString() });
    setDone(true);
    refetchCtx();
    toast('Submitted');
  };

  const progress = questions.length ? Math.round(((idx + 1) / questions.length) * 100) : 0;
  const due = ctx?.due_at ? dayjs(ctx.due_at).format('D MMM YYYY, HH:mm') : '';

  const theme = useMemo(
    () => ({
      algorithm: mode === 'dark' ? antTheme.darkAlgorithm : antTheme.defaultAlgorithm,
      token: { colorPrimary: primary, borderRadius: 12, fontSize: 15 },
    }),
    [mode, primary],
  );

  if (ctxLoading) return <div style={{ padding: 48, textAlign: 'center' }}>Loading…</div>;
  if (!ctx?.assignment_id) {
    return (
      <div style={{ maxWidth: 420, margin: '4rem auto', padding: 24, textAlign: 'center' }}>
        <Typography.Title level={3}>Link not found</Typography.Title>
        <Typography.Paragraph type="secondary">This link may be expired or revoked. Ask your teacher for a new one.</Typography.Paragraph>
      </div>
    );
  }

  return (
    <ConfigProvider theme={theme}>
      <App>
        <div style={{ minHeight: '100vh', background: mode === 'dark' ? '#0f1115' : '#f4f5f7', padding: '16px 16px 48px' }}>
          <div style={{ maxWidth: 720, margin: '0 auto' }}>
            <header style={{ marginBottom: 24 }}>
              <Typography.Title level={2} style={{ marginBottom: 4 }}>{ctx.title}</Typography.Title>
              <Typography.Text type="secondary">{ctx.teacher_name} · Due {due}</Typography.Text>
              {questions.length > 1 && <Progress percent={progress} showInfo={false} style={{ marginTop: 16 }} />}
            </header>

            {done || readOnly ? (
              <div style={{ background: mode === 'dark' ? '#1a1d24' : '#fff', borderRadius: 16, padding: 24 }}>
                <CheckCircleOutlined style={{ fontSize: 32, color: primary }} />
                <Typography.Title level={4}>Submitted</Typography.Title>
                {showGrades && (
                  <Typography.Paragraph>
                    Score: <b>{ctx.total_score ?? '—'}</b>
                  </Typography.Paragraph>
                )}
                <Typography.Paragraph type="secondary">Your answers are locked. {showGrades ? 'Feedback is shown on each question below.' : 'Your teacher will release grades when ready.'}</Typography.Paragraph>
              </div>
            ) : (
              q && (
                <div style={{ background: mode === 'dark' ? '#1a1d24' : '#fff', borderRadius: 16, padding: 24, boxShadow: '0 8px 30px rgba(0,0,0,.06)' }}>
                  <Typography.Text type="secondary">Question {idx + 1} of {questions.length}</Typography.Text>
                  <Typography.Paragraph style={{ fontSize: 17, marginTop: 8 }}>{q.prompt_md}</Typography.Paragraph>
                  {q.kind === 'text' ? (
                    <>
                      <Input.TextArea
                        rows={q.text_mode === 'long' ? 6 : 2}
                        value={text}
                        onChange={(e) => setText(e.target.value)}
                        onBlur={saveText}
                        placeholder="Your answer"
                        aria-label="Answer text"
                      />
                      <Button type="link" onClick={saveText} style={{ marginTop: 8 }}>Save draft</Button>
                    </>
                  ) : (
                    <AudioAnswer q={q} submissionId={submissionId} readOnly={false} onSaved={refetchQ} />
                  )}
                  <div style={{ display: 'flex', justifyContent: 'space-between', marginTop: 24, gap: 8 }}>
                    <Button disabled={idx === 0} onClick={() => setIdx((i) => i - 1)}>Back</Button>
                    {idx < questions.length - 1 ? (
                      <Button type="primary" onClick={() => setIdx((i) => i + 1)}>Next</Button>
                    ) : (
                      <Button type="primary" onClick={submitAll}>Submit</Button>
                    )}
                  </div>
                </div>
              )
            )}

            {(readOnly || showGrades) && questions.map((item: any) => (
              <div key={item.id} style={{ marginTop: 16, background: mode === 'dark' ? '#1a1d24' : '#fff', borderRadius: 12, padding: 16 }}>
                <Typography.Text strong>{item.prompt_md}</Typography.Text>
                {item.kind === 'text' && <div style={{ marginTop: 8 }}>{item.text_value}</div>}
                {item.kind === 'audio' && <AudioAnswer q={item} submissionId={submissionId} readOnly showGrades={showGrades} onSaved={() => {}} />}
                {showGrades && item.feedback && <Typography.Paragraph type="secondary" style={{ marginTop: 8 }}>{item.feedback} {item.score != null ? `(${item.score}/100)` : ''}</Typography.Paragraph>}
              </div>
            ))}
          </div>
        </div>
      </App>
    </ConfigProvider>
  );
}
