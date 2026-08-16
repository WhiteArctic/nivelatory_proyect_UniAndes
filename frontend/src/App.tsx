import { FormEvent, useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, Job, User } from "./api";

type View = "jobs" | "upload";
const active = (status?: Job["status"]) => status === "queued" || status === "processing";

export function App() {
  const client = useQueryClient();
  const [user, setUser] = useState<User | null>(null);
  const [checkingSession, setCheckingSession] = useState(true);
  const [view, setView] = useState<View>("jobs");
  const [selectedJob, setSelectedJob] = useState<string | null>(null);

  useEffect(() => { api.me().then(({ user }) => setUser(user)).catch(() => setUser(null)).finally(() => setCheckingSession(false)); }, []);
  const logout = async () => { await api.logout(); client.clear(); setUser(null); setSelectedJob(null); setView("jobs"); };

  if (checkingSession) return <main className="center"><p>Comprobando sesión...</p></main>;
  if (!user) return <Auth onAuthenticated={(next) => setUser(next)} />;

  return <div className="shell">
    <header className="topbar"><div><span className="eyebrow">PLATAFORMA OKF</span><h1>Conversión documental</h1></div><div className="account"><span>{user.email}</span><button className="quiet" onClick={logout}>Cerrar sesión</button></div></header>
    <div className="layout"><aside><button className={view === "jobs" ? "nav selected" : "nav"} onClick={() => { setView("jobs"); setSelectedJob(null); }}>Mis trabajos</button><button className={view === "upload" ? "nav selected" : "nav"} onClick={() => setView("upload")}>Nueva conversión</button><p className="sidebar-note">Formatos base: Markdown y texto. Los resultados se publican solo tras validar el bundle.</p></aside>
      <main className="content">{view === "upload" ? <Upload onCreated={(id) => { setSelectedJob(id); setView("jobs"); }} /> : <Jobs selectedID={selectedJob} onSelect={setSelectedJob} />}</main>
    </div>
  </div>;
}

function Auth({ onAuthenticated }: { onAuthenticated: (user: User) => void }) {
  const [mode, setMode] = useState<"login" | "register">("login"); const [email, setEmail] = useState(""); const [password, setPassword] = useState("");
  const mutation = useMutation({ mutationFn: () => mode === "login" ? api.login(email, password) : api.register(email, password), onSuccess: ({ user }) => onAuthenticated(user) });
  const submit = (event: FormEvent) => { event.preventDefault(); mutation.mutate(); };
  return <main className="auth-page"><section className="auth-card"><span className="eyebrow">PLATAFORMA OKF</span><h1>Conversión documental asíncrona</h1><p>Convierte documentos en bundles de conocimiento validados.</p><form onSubmit={submit}><label>Correo electrónico<input type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} required /></label><label>Contraseña<input type="password" autoComplete={mode === "login" ? "current-password" : "new-password"} minLength={8} value={password} onChange={(e) => setPassword(e.target.value)} required /></label>{mutation.error && <p className="error">{mutation.error.message}</p>}<button disabled={mutation.isPending}>{mutation.isPending ? "Procesando..." : mode === "login" ? "Iniciar sesión" : "Crear cuenta"}</button></form><button className="link" onClick={() => { setMode(mode === "login" ? "register" : "login"); mutation.reset(); }}>{mode === "login" ? "¿No tienes cuenta? Regístrate" : "¿Ya tienes cuenta? Inicia sesión"}</button></section></main>;
}

function Upload({ onCreated }: { onCreated: (id: string) => void }) {
  const [file, setFile] = useState<File | null>(null); const mutation = useMutation({ mutationFn: api.upload, onSuccess: ({ job_id }) => onCreated(job_id) });
  const submit = (event: FormEvent) => { event.preventDefault(); if (file) mutation.mutate(file); };
  return <section><div className="page-title"><div><span className="eyebrow">NUEVO TRABAJO</span><h2>Convertir un documento</h2></div></div><div className="card upload-card"><h3>Archivo de origen</h3><p>Sube un archivo <code>.md</code> o <code>.txt</code> de hasta 10 MB. La carga devuelve de inmediato; el procesamiento se realiza por un worker independiente.</p><form onSubmit={submit}><label className="file-input"><input type="file" accept=".md,.txt,text/plain,text/markdown" onChange={(e) => setFile(e.target.files?.[0] ?? null)} /><span>{file ? `${file.name} (${formatBytes(file.size)})` : "Seleccionar archivo"}</span></label>{mutation.error && <p className="error">{mutation.error.message}</p>}<button disabled={!file || mutation.isPending}>{mutation.isPending ? "Enviando..." : "Crear trabajo de conversión"}</button></form></div></section>;
}

function Jobs({ selectedID, onSelect }: { selectedID: string | null; onSelect: (id: string) => void }) {
  const jobsQuery = useQuery({ queryKey: ["jobs"], queryFn: api.jobs, refetchInterval: 3000 });
  const selected = useMemo(() => selectedID ?? jobsQuery.data?.jobs[0]?.id ?? null, [selectedID, jobsQuery.data]);
  return <section><div className="page-title"><div><span className="eyebrow">SEGUIMIENTO</span><h2>Mis trabajos</h2></div><span className="muted">Se actualiza cada 3 segundos mientras hay trabajos activos.</span></div>{jobsQuery.error && <p className="error">{jobsQuery.error.message}</p>}{jobsQuery.isLoading ? <p>Cargando trabajos...</p> : jobsQuery.data?.jobs.length === 0 ? <div className="empty">Aún no tienes trabajos. Crea una nueva conversión para comenzar.</div> : <div className="jobs-grid"><div className="jobs-list">{jobsQuery.data?.jobs.map((job) => <button key={job.id} className={job.id === selected ? "job-row selected" : "job-row"} onClick={() => onSelect(job.id)}><span className={`status ${job.status}`}>{statusLabel(job.status)}</span><strong>{shortID(job.id)}</strong><small>{formatDate(job.created_at)} · Intento {job.attempt}/{job.max_attempts}</small></button>)}</div>{selected && <JobDetail id={selected} />}</div>}</section>;
}

function JobDetail({ id }: { id: string }) {
  const query = useQuery({ queryKey: ["job", id], queryFn: () => api.job(id), refetchInterval: (state) => active(state.state.data?.job.status) ? 2500 : false });
  if (query.isLoading) return <div className="card">Cargando detalle...</div>; if (query.error) return <div className="card error">{query.error.message}</div>; const job = query.data!.job;
  return <article className="card detail"><div className="detail-heading"><div><span className={`status ${job.status}`}>{statusLabel(job.status)}</span><h3>Trabajo {shortID(job.id)}</h3></div>{job.status === "succeeded" && <a className="button" href={api.downloadURL(job.id)}>Descargar ZIP</a>}</div><dl><div><dt>Estado</dt><dd>{statusLabel(job.status)}</dd></div><div><dt>Intentos</dt><dd>{job.attempt} de {job.max_attempts}</dd></div><div><dt>Creado</dt><dd>{formatDate(job.created_at)}</dd></div>{job.completed_at && <div><dt>Finalizado</dt><dd>{formatDate(job.completed_at)}</dd></div>}</dl>{active(job.status) && <p className="notice">El documento se procesa en segundo plano. Puedes cerrar esta vista: el trabajo continuará.</p>}{job.status === "failed" && <p className="error">{job.error_message ?? "La conversión no pudo completarse."}</p>}{job.bundle && <div className="bundle"><h4>Bundle publicado</h4><p>Validación: <strong>{job.bundle.validation_status}</strong> · {formatBytes(job.bundle.size_bytes)}</p><code>{job.bundle.sha256}</code></div>}</article>;
}
function statusLabel(status: Job["status"]) { return ({ queued: "En cola", processing: "Procesando", succeeded: "Completado", failed: "Fallido" })[status]; }
function shortID(id: string) { return id.slice(0, 8); }
function formatDate(value: string) { return new Intl.DateTimeFormat("es-CO", { dateStyle: "medium", timeStyle: "short" }).format(new Date(value)); }
function formatBytes(bytes: number) { return bytes < 1024 * 1024 ? `${Math.ceil(bytes / 1024)} KB` : `${(bytes / 1024 / 1024).toFixed(1)} MB`; }

