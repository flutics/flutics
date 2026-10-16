import { useMemo, useState } from 'react';
import { App, Button, Card, Col, DatePicker, Form, Input, InputNumber, List, Modal, Row, Select, Space, Statistic, Table, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import { action, query, toast, useAction, useQuery, usePrimaryColor, useTheme } from '@meadow/sdk';

async function tokenHash(raw: string) {
  const buf = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(raw));
  return [...new Uint8Array(buf)].map((b) => b.toString(16).padStart(2, '0')).join('');
}

function newToken() {
  const a = crypto.randomUUID().replace(/-/g, '');
  const b = crypto.randomUUID().replace(/-/g, '');
  return a + b;
}

export default function TeacherApp() {
  const { rows, refetch } = useQuery('dashboard', {});
  const [view, setView] = useState<'dash' | 'detail'>('dash');
  const [assignmentId, setAssignmentId] = useState<string | null>(null);
  const detail = useQuery('assignment_detail', { assignment_id: assignmentId }, { enabled: !!assignmentId });
  const inbox = useQuery('inbox', { assignment_id: assignmentId }, { enabled: !!assignmentId });
  const [gradeId, setGradeId] = useState<string | null>(null);
  const grade = useQuery('grade_view', { assignment_id: assignmentId, submission_id: gradeId }, { enabled: !!assignmentId && !!gradeId });
  const create = useAction('create_assignment');
  const addQ = useAction('add_question');
  const addLink = useAction('add_student_link');
  const saveGrade = useAction('save_grade');
  const markGraded = useAction('mark_graded');
  const release = useAction('release_grades');
  const [links, setLinks] = useState<{ name: string; token: string }[]>([]);
  const primary = usePrimaryColor() || '#6366f1';

  const open = (id: string) => {
    setAssignmentId(id);
    setView('detail');
    setGradeId(null);
  };

  const copy = (text: string) => {
    navigator.clipboard.writeText(text);
    toast('Copied');
  };

  const addStudent = async (name: string, email?: string) => {
    if (!assignmentId) return;
    const raw = newToken();
    const hash = await tokenHash(raw);
    const due = detail.rows[0]?.due_at;
    await addLink.run({
      assignment_id: assignmentId,
      student_name: name,
      email: email || null,
      token_hash: hash,
      expires_at: due || null,
    });
    const path = `${window.location.origin}/p/acme-sales/homework/t/${raw}`;
    setLinks((x) => [...x, { name, token: path }]);
    inbox.refetch();
  };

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

  if (view === 'dash') {
    return (
      <div style={{ padding: 24, maxWidth: 960, margin: '0 auto' }}>
        <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 16 }}>
          <Typography.Title level={3} style={{ margin: 0 }}>Homework</Typography.Title>
          <Button
            type="primary"
            onClick={() => {
              let title = 'New assignment';
              Modal.confirm({
                title: 'New assignment',
                content: (
                  <Form layout="vertical" id="new-asg" onFinish={async (v) => {
                    await create.run({ ...v, due_at: v.due_at.toISOString() });
                    refetch();
                    Modal.destroyAll();
                  }}>
                    <Form.Item name="title" label="Title" initialValue={title} rules={[{ required: true }]}><Input /></Form.Item>
                    <Form.Item name="teacher_name" label="Teacher name" initialValue="Ms. Rivera" rules={[{ required: true }]}><Input /></Form.Item>
                    <Form.Item name="instructions_md" label="Instructions"><Input.TextArea rows={3} /></Form.Item>
                    <Form.Item name="due_at" label="Due" rules={[{ required: true }]}><DatePicker showTime style={{ width: '100%' }} /></Form.Item>
                  </Form>
                ),
                okText: 'Create',
                onOk: () => document.querySelector<HTMLFormElement>('#new-asg')?.requestSubmit(),
              });
            }}
          >
            New assignment
          </Button>
        </Space>
        <Row gutter={[16, 16]}>
          {rows.map((r: any) => {
            const pct = r.students ? Math.round((Number(r.submitted) / Number(r.students)) * 100) : 0;
            return (
              <Col xs={24} md={12} key={r.id}>
                <Card hoverable onClick={() => open(r.id)} title={r.title} extra={<Tag color={r.grades_released ? 'green' : 'default'}>{r.grades_released ? 'Released' : 'Draft grades'}</Tag>}>
                  <Statistic title="Completion" value={pct} suffix="%" />
                  <Typography.Text type="secondary">Due {dayjs(r.due_at).format('D MMM')}</Typography.Text>
                </Card>
              </Col>
            );
          })}
        </Row>
      </div>
    );
  }

  const a = detail.rows[0];
  return (
    <div style={{ padding: 16, maxWidth: 1100, margin: '0 auto' }}>
      <Button type="link" onClick={() => setView('dash')}>← Assignments</Button>
      <Typography.Title level={3}>{a?.title}</Typography.Title>
      <Typography.Paragraph type="secondary">{a?.teacher_name} · Due {dayjs(a?.due_at).format('D MMM YYYY, HH:mm')}</Typography.Paragraph>

      <Row gutter={16}>
        <Col xs={24} lg={14}>
          <Card title="Questions" extra={
            <Button size="small" onClick={() => {
              Modal.confirm({
                title: 'Add question',
                content: (
                  <Form id="add-q" layout="vertical" onFinish={async (v) => {
                    await addQ.run({ assignment_id: assignmentId, position: questions.length, ...v });
                    detail.refetch();
                    Modal.destroyAll();
                  }}>
                    <Form.Item name="kind" label="Type" initialValue="text"><Select options={[{ value: 'text', label: 'Text' }, { value: 'audio', label: 'Audio' }]} /></Form.Item>
                    <Form.Item name="prompt_md" label="Prompt" rules={[{ required: true }]}><Input.TextArea /></Form.Item>
                    <Form.Item name="audio_limit_sec" label="Audio limit (sec)"><InputNumber min={5} max={300} /></Form.Item>
                  </Form>
                ),
                onOk: () => document.querySelector<HTMLFormElement>('#add-q')?.requestSubmit(),
              });
            }}>Add</Button>
          }>
            <List dataSource={questions} renderItem={(q: any, i: number) => <List.Item>{i + 1}. <Tag>{q.kind}</Tag> {q.prompt_md}</List.Item>} />
          </Card>
        </Col>
        <Col xs={24} lg={10}>
          <Card title="Students" extra={
            <Space>
              <Button size="small" onClick={() => {
                const name = prompt('Student name');
                if (name) addStudent(name);
              }}>Add</Button>
              <Button size="small" disabled={!links.length} onClick={() => copy(links.map((l) => `${l.name},${l.token}`).join('\n'))}>Copy CSV</Button>
            </Space>
          }>
            <Table
              size="small"
              pagination={false}
              dataSource={inbox.rows}
              rowKey="link_id"
              columns={[
                { title: 'Student', dataIndex: 'student_name' },
                { title: 'Status', dataIndex: 'status', render: (s) => <Tag>{s}</Tag> },
                {
                  title: '',
                  render: (_, r) => (
                    <Space>
                      <Button size="small" type="link" onClick={() => setGradeId(r.submission_id)} disabled={!r.submission_id}>Grade</Button>
                    </Space>
                  ),
                },
              ]}
            />
          </Card>
          <Button style={{ marginTop: 12 }} onClick={() => release.run({ id: assignmentId, grades_released: true })}>Release grades</Button>
        </Col>
      </Row>

      {gradeId && (
        <Card style={{ marginTop: 16 }} title={`Grading · ${grade.rows[0]?.student_name}`}>
          {answers.map((an: any) => (
            <div key={an.question_id} style={{ marginBottom: 16, paddingBottom: 16, borderBottom: '1px solid #eee' }}>
              <Typography.Text strong>{an.prompt_md}</Typography.Text>
              {an.kind === 'text' && <div>{an.text_value}</div>}
              <Space style={{ marginTop: 8 }}>
                <InputNumber min={0} max={100} placeholder="Score" defaultValue={an.score} onChange={(v) => saveGrade.run({ submission_id: gradeId, question_id: an.question_id, score: v })} />
                <Input placeholder="Feedback" defaultValue={an.feedback} onBlur={(e) => saveGrade.run({ submission_id: gradeId, question_id: an.question_id, feedback: e.target.value })} />
              </Space>
            </div>
          ))}
          <Button type="primary" onClick={async () => {
            const total = answers.reduce((s: number, x: any) => s + (Number(x.score) || 0), 0);
            await markGraded.run({ id: gradeId, status: 'graded', total_score: total });
            toast('Marked graded');
            inbox.refetch();
          }}>Save & mark graded</Button>
        </Card>
      )}
    </div>
  );
}
