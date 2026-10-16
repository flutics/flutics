import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { action, navigateApp, useAppRoute, useTheme } from '@meadow/sdk';
import eleicao from './eleicao.json';
import css from './urna.css';
import { elmo, gato_de_nariz as gato, gayto, pablo, pato_de_gravata as pato, pingu, tromba, turtle } from './assets';

type Pessoa = { numero?: string; nome: string; partido: string; foto?: string; vice?: Pessoa };
type Cargo = { nome: string; digitos: number; possui_vice: boolean; voto_em_legenda: boolean; candidatos: Pessoa[] };
type Eleicao = { partidos: { sigla: string; numero: string }[]; cargos: Cargo[] };
type Voto = { cargo: string; tipo: 'candidato' | 'legenda' | 'branco' | 'nulo'; numero: string | null; nome?: string; partido?: string };

const E = eleicao as Eleicao;
const IMG: Record<string, string> = {
  'assets/elmo.png': elmo, 'assets/gato-de-nariz.png': gato, 'assets/gayto.png': gayto, 'assets/pablo.png': pablo,
  'assets/pato-de-gravata.png': pato, 'assets/pingu.png': pingu, 'assets/tromba.png': tromba, 'assets/turtle.png': turtle,
};
const img = (p?: string) => (p ? IMG[p] : undefined);
const SESSAO = Math.random().toString(36).slice(2, 12);

function playUrnaSound() {
  try {
    const A = window.AudioContext || (window as any).webkitAudioContext; if (!A) return;
    const c = new A(), t = c.currentTime;
    [[660, 0, .12], [880, .14, .12], [1175, .29, .24]].forEach(([f, o, d]) => {
      const x = c.createOscillator(), g = c.createGain(); x.frequency.value = f;
      g.gain.setValueAtTime(.0001, t + o); g.gain.exponentialRampToValueAtTime(.15, t + o + .01); g.gain.exponentialRampToValueAtTime(.0001, t + o + d);
      x.connect(g); g.connect(c.destination); x.start(t + o); x.stop(t + o + d + .02);
    });
    setTimeout(() => c.close(), 800);
  } catch { /* no audio */ }
}

const BOOT: [string, number][] = [['Carregando configuração...', 20], ['Validando cargos e candidaturas...', 45], ['Preparando imagens...', 70], ['Inicializando urna...', 100]];

export default function Urna() {
  const mode = useTheme();
  const route = useAppRoute();
  const [boot, setBoot] = useState(0);
  const [officeIndex, setOffice] = useState(() => {
    const m = /^\/cargo\/(\d+)/.exec(route.path); const n = m ? Number(m[1]) - 1 : 0;
    return n >= 0 && n < E.cargos.length ? n : 0;
  });
  const [digits, setDigits] = useState('');
  const [blankVote, setBlank] = useState(false);
  const [recorded, setRecorded] = useState(false);
  const [overlay, setOverlay] = useState<null | { title: string; sub?: string }>(null);
  const [saveError, setSaveError] = useState(false);
  const votes = useRef<Voto[]>([]);
  const frame = useRef<HTMLDivElement>(null);
  const [scale, setScale] = useState(1);

  const o = E.cargos[officeIndex];
  const cand = o.candidatos.find(c => String(c.numero).padStart(o.digitos, '0') === digits) || null;
  const legend = (() => {
    if (!o.voto_em_legenda || digits.length !== o.digitos) return null;
    const p = E.partidos.find(p => p.numero === digits.slice(0, 2)); return p ? { ...p, numero: digits } : null;
  })();
  const complete = digits.length === o.digitos;

  useEffect(() => {
    let i = 0; const t = setInterval(() => { i++; setBoot(i); if (i >= BOOT.length) clearInterval(t); }, 180);
    return () => clearInterval(t);
  }, []);

  useLayoutEffect(() => {
    const f = frame.current; if (!f) return;
    const ro = new ResizeObserver(() => setScale(Math.min(f.clientWidth / 800, f.clientHeight / 600)));
    ro.observe(f); return () => ro.disconnect();
  }, []);

  const goto = useCallback((n: number) => {
    setOffice(n); setDigits(''); setBlank(false); setRecorded(false); setOverlay(null);
    navigateApp(n === 0 ? '/' : `/cargo/${n + 1}`, '', true);
  }, []);

  const typeDigit = (d: string) => { if (recorded || blankVote || digits.length >= o.digitos) return; setDigits(digits + d); };
  const correct = () => { if (recorded) return; setDigits(''); setBlank(false); };
  const blank = () => { if (recorded || !o.voto_em_legenda) return; setDigits(''); setBlank(true); };
  const confirm = () => {
    if (recorded || !(blankVote || cand || legend || complete)) return;
    const v: Voto = blankVote ? { cargo: o.nome, tipo: 'branco', numero: null }
      : cand ? { cargo: o.nome, tipo: 'candidato', numero: String(cand.numero), nome: cand.nome, partido: cand.partido }
      : legend ? { cargo: o.nome, tipo: 'legenda', numero: legend.numero, partido: legend.sigla }
      : { cargo: o.nome, tipo: 'nulo', numero: digits };
    votes.current.push(v);
    setRecorded(true);
    action('votar', { sessao: SESSAO, cargo: v.cargo, tipo: v.tipo, numero: v.numero }).then(() => setSaveError(false), () => setSaveError(true));
    if (officeIndex === E.cargos.length - 1) { setOverlay({ title: 'FIM' }); playUrnaSound(); }
    else { setOverlay(v.tipo === 'nulo' ? { title: 'Número Errado', sub: 'VOTO NULO' } : { title: 'VOTO COMPUTADO' }); setTimeout(() => goto(officeIndex + 1), 750); }
  };
  const tally = () => {
    const summary = { apurado_em: new Date().toISOString(), total_votos: votes.current.length, cargos: E.cargos.map(c => {
      const entries = votes.current.filter(v => v.cargo === c.nome); const counts: Record<string, number> = {};
      for (const v of entries) { const k = v.tipo === 'candidato' ? `${v.numero} - ${v.nome} (${v.partido})` : v.tipo === 'legenda' ? `Legenda ${v.partido}` : v.tipo === 'branco' ? 'Branco' : 'Nulo'; counts[k] = (counts[k] || 0) + 1; }
      return { nome: c.nome, total: entries.length, resultado: counts, votos: entries };
    }) };
    const url = URL.createObjectURL(new Blob([JSON.stringify(summary, null, 2)], { type: 'application/json' }));
    const a = document.createElement('a'); a.href = url; a.download = 'apuracao.json'; a.click(); URL.revokeObjectURL(url);
  };

  const keys = useRef({ typeDigit, correct, blank, confirm, tally, reset: () => goto(0) });
  keys.current = { typeDigit, correct, blank, confirm, tally, reset: () => goto(0) };
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      const k = keys.current;
      if (/^[0-9]$/.test(e.key)) return k.typeDigit(e.key);
      if (e.key === 'Backspace' || e.key === 'ArrowLeft') return k.correct();
      if (e.key.toLowerCase() === 'b') return k.blank();
      if (e.key === 'Enter') return k.confirm();
      if (e.key === 'Escape') return k.reset();
      if (e.key.toLowerCase() === 'a') return k.tally();
    };
    document.addEventListener('keydown', h); return () => document.removeEventListener('keydown', h);
  }, []);

  let instruction = `Digite ${o.digitos} números do candidato.`;
  if (blankVote) instruction = 'Voto em branco. Aperte CONFIRMA para registrar.';
  else if (cand) instruction = 'Confira os dados e confirme seu voto.';
  else if (legend) instruction = 'Confira a legenda e confirme seu voto.';
  else if (complete) instruction = 'VOTO NULO';
  const showVice = o.possui_vice && !!cand?.vice?.foto;
  const small = o.digitos >= 4;
  const booting = boot < BOOT.length;

  return (
    <div className="urna" data-mode={mode}>
      <style>{css}</style>
      <div className="stage">
        <div id="scaleFrame" ref={frame}>
          <div id="visor" style={{ transform: `scale(${scale})` }}>
            <header className="header"><div className="symbol">MF</div><div className="brand">JUSTIÇA MUNDO FALSENSE<small>SIMULADOR DE VOTAÇÃO · ELEIÇÃO EDUCATIVA</small></div><div className="election">ELEIÇÃO SIMULADA<br />2026 · 1º TURNO</div></header>
            <main className="content">
              <div className="title">SEU VOTO PARA <span>{o.nome.toUpperCase()}</span></div>
              <div className="instruction">{instruction}</div>
              <section className="leftArea">
                <div className="numberLabel">NÚMERO:</div>
                <div className="digits">{Array.from({ length: o.digitos }, (_, i) => (
                  <div key={i} className={'digit' + (small ? ' sm' : '') + (i === digits.length && !recorded && !blankVote ? ' cur' : '')}>{digits[i] || ''}</div>
                ))}</div>
                {(cand || legend || (complete && !blankVote)) && (
                  <div className="info">
                    <div className="name">{cand ? cand.nome : legend ? 'VOTO NA LEGENDA' : 'Número Errado'}</div>
                    <div className="partyLine">{cand ? 'Partido: ' + cand.partido : legend ? legend.sigla : ''}</div>
                    <div className="extra">{cand ? (o.possui_vice && cand.vice ? `Vice: ${cand.vice.nome} (${cand.vice.partido})` : o.nome) : legend ? 'Voto válido para o partido' : ''}</div>
                  </div>
                )}
                {blankVote && <div className="blankText">VOTO EM BRANCO</div>}
              </section>
              {cand && (cand.foto || showVice) && (
                <div className="photoFrame">
                  {cand.foto && <div className="portrait"><img src={img(cand.foto)} alt={cand.nome} /><div className="role">Candidato</div><div className="person">{cand.nome}</div></div>}
                  {showVice && <div className="portrait vice"><img src={img(cand.vice!.foto)} alt={cand.vice!.nome} /><div className="role">Vice</div><div className="person">{cand.vice!.nome}</div></div>}
                </div>
              )}
            </main>
            <footer className="footer"><div className="help"><span className="green">Aperte a tecla VERDE</span> para CONFIRMAR este voto.<br /><span className="orange">Aperte a tecla LARANJA</span> para CORRIGIR.</div></footer>
            {overlay && <div className="overlay"><div>{overlay.title}</div>{overlay.sub && <small>{overlay.sub}</small>}</div>}
            {booting && (
              <div id="boot"><div className="boot-title">JUSTIÇA MUNDO FALSENSE</div><div className="boot-sub">Inicializando urna</div>
                <div className="progress"><div className="progress-fill" style={{ width: (BOOT[Math.max(0, boot - 1)]?.[1] ?? 0) + '%' }} /></div>
                <div className="boot-status">{BOOT[Math.min(boot, BOOT.length - 1)][0]}</div></div>
            )}
          </div>
        </div>
        <div className="keypad" role="group" aria-label="Teclado da urna">
          <div className="keys">
            {['1', '2', '3', '4', '5', '6', '7', '8', '9', '0'].map(k => (
              <button key={k} type="button" className={'key' + (k === '0' ? ' zero' : '')} onClick={() => typeDigit(k)}>{k}</button>
            ))}
          </div>
          <div className="actions">
            <button type="button" className="key branco" onClick={blank} disabled={!o.voto_em_legenda}>BRANCO</button>
            <button type="button" className="key corrige" onClick={correct}>CORRIGE</button>
            <button type="button" className="key confirma" onClick={confirm}>CONFIRMA</button>
          </div>
          {saveError && <div className="save-error" role="status">Voto não enviado ao servidor</div>}
        </div>
      </div>
    </div>
  );
}
