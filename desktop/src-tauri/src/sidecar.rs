use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::HashMap;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicI64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tauri::{AppHandle, Emitter, Manager};
use tokio::sync::oneshot;

#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

#[cfg(target_os = "windows")]
const CREATE_NO_WINDOW: u32 = 0x0800_0000;

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct SidecarEventPayload {
    pub event: String,
    pub data: Value,
}

#[derive(Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct EngineStatus {
    pub media_alive: bool,
    pub pan_alive: bool,
    pub media_error: String,
    pub pan_error: String,
    pub ready_payload: Option<Value>,
}

struct PendingMap {
    map: Mutex<HashMap<i64, oneshot::Sender<Result<Value, String>>>>,
}

impl PendingMap {
    fn new() -> Self {
        Self {
            map: Mutex::new(HashMap::new()),
        }
    }

    fn insert(&self, id: i64, tx: oneshot::Sender<Result<Value, String>>) {
        if let Ok(mut m) = self.map.lock() {
            m.insert(id, tx);
        }
    }

    fn resolve(&self, id: i64, res: Result<Value, String>) {
        if let Ok(mut m) = self.map.lock() {
            if let Some(tx) = m.remove(&id) {
                let _ = tx.send(res);
            }
        }
    }

    fn fail_all(&self, reason: &str) {
        if let Ok(mut m) = self.map.lock() {
            for (_, tx) in m.drain() {
                let _ = tx.send(Err(reason.to_string()));
            }
        }
    }
}

/// Route unified sift-engine events to the frontend event channels.
fn emit_routed(app: &AppHandle, ev: &str, data: Value) {
    let is_pan = matches!(
        ev,
        "tasks" | "progress" | "addProgress" | "listProgress" | "tgScanProgress" | "captcha"
    );
    let is_both = matches!(ev, "ready" | "fatal" | "exited");

    if is_both {
        let payload = SidecarEventPayload {
            event: ev.to_string(),
            data: data.clone(),
        };
        let _ = app.emit("media-event", payload.clone());
        let _ = app.emit("pan-event", payload);
    } else if is_pan {
        let _ = app.emit(
            "pan-event",
            SidecarEventPayload {
                event: ev.to_string(),
                data,
            },
        );
    } else {
        let _ = app.emit(
            "media-event",
            SidecarEventPayload {
                event: ev.to_string(),
                data,
            },
        );
    }
}

pub struct NdjsonSidecar {
    name: String,
    stdin: Mutex<Option<ChildStdin>>,
    child: Mutex<Option<Child>>,
    next_id: AtomicI64,
    pending: Arc<PendingMap>,
    alive: Arc<AtomicBool>,
    last_error: Arc<Mutex<String>>,
}

impl NdjsonSidecar {
    pub fn spawn<F>(
        name: &str,
        mut cmd: Command,
        app: AppHandle,
        on_event: F,
    ) -> Result<Arc<Self>, String>
    where
        F: Fn(&str, &Value) + Send + Sync + 'static,
    {
        cmd.stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());

        #[cfg(target_os = "windows")]
        cmd.creation_flags(CREATE_NO_WINDOW);

        let mut child = cmd
            .spawn()
            .map_err(|e| format!("无法启动 {name}：{e}"))?;

        let stdin = child.stdin.take().ok_or_else(|| format!("{name} 缺少 stdin"))?;
        let stdout = child.stdout.take().ok_or_else(|| format!("{name} 缺少 stdout"))?;
        let stderr = child.stderr.take().ok_or_else(|| format!("{name} 缺少 stderr"))?;

        let pending = Arc::new(PendingMap::new());
        let alive = Arc::new(AtomicBool::new(true));
        let last_error = Arc::new(Mutex::new(String::new()));

        let sidecar = Arc::new(Self {
            name: name.to_string(),
            stdin: Mutex::new(Some(stdin)),
            child: Mutex::new(Some(child)),
            next_id: AtomicI64::new(1),
            pending: pending.clone(),
            alive: alive.clone(),
            last_error: last_error.clone(),
        });

        // Stderr reader thread
        let err_name = name.to_string();
        let err_store = last_error.clone();
        std::thread::Builder::new()
            .name(format!("{err_name}-stderr"))
            .spawn(move || {
                let reader = BufReader::new(stderr);
                for line in reader.lines().map_while(Result::ok) {
                    let trimmed = line.trim();
                    if !trimmed.is_empty() {
                        eprintln!("[{err_name}] {trimmed}");
                        if let Ok(mut s) = err_store.lock() {
                            *s = trimmed.to_string();
                        }
                    }
                }
            })
            .ok();

        // Stdout NDJSON reader thread
        let out_name = name.to_string();
        let out_pending = pending.clone();
        let out_alive = alive.clone();
        let out_err = last_error.clone();
        let app_clone = app.clone();
        std::thread::Builder::new()
            .name(format!("{out_name}-stdout"))
            .spawn(move || {
                let mut reader = BufReader::with_capacity(256 * 1024, stdout);
                let mut line = String::new();
                loop {
                    line.clear();
                    match reader.read_line(&mut line) {
                        Ok(0) => break,
                        Ok(_) => {
                            let trimmed = line.trim();
                            if trimmed.is_empty() {
                                continue;
                            }
                            match serde_json::from_str::<Value>(trimmed) {
                                Ok(val) => {
                                    if let Some(id) = val.get("id").and_then(|v| v.as_i64()) {
                                        if let Some(err) = val.get("error").and_then(|v| v.as_str()) {
                                            if !err.is_empty() {
                                                out_pending.resolve(id, Err(err.to_string()));
                                                continue;
                                            }
                                        }
                                        let result = val.get("result").cloned().unwrap_or(Value::Null);
                                        out_pending.resolve(id, Ok(result));
                                    } else if let Some(ev) = val.get("event").and_then(|v| v.as_str()) {
                                        let data = val.get("data").cloned().unwrap_or(Value::Null);
                                        if ev == "fatal" {
                                            if let Some(msg) = data.as_str() {
                                                if let Ok(mut s) = out_err.lock() {
                                                    *s = msg.to_string();
                                                }
                                            }
                                        }
                                        on_event(ev, &data);
                                        emit_routed(&app_clone, ev, data);
                                    }
                                }
                                Err(e) => {
                                    eprintln!("[{out_name}] non-json stdout: {e} ({trimmed})");
                                }
                            }
                        }
                        Err(e) => {
                            eprintln!("[{out_name}] stdout read error: {e}");
                            break;
                        }
                    }
                }
                out_alive.store(false, Ordering::SeqCst);
                let reason = out_err
                    .lock()
                    .map(|s| s.clone())
                    .unwrap_or_default();
                let msg = if reason.is_empty() {
                    format!("{out_name} 已退出")
                } else {
                    format!("{out_name} 已退出：{reason}")
                };
                out_pending.fail_all(&msg);
                emit_routed(&app_clone, "exited", json!({ "error": msg }));
            })
            .ok();

        Ok(sidecar)
    }

    pub fn is_alive(&self) -> bool {
        self.alive.load(Ordering::SeqCst)
    }

    pub fn last_error(&self) -> String {
        self.last_error
            .lock()
            .map(|s| s.clone())
            .unwrap_or_default()
    }

    fn write_frame(&self, frame: &Value) -> Result<(), String> {
        let mut guard = self
            .stdin
            .lock()
            .map_err(|_| format!("{} stdin 锁异常", self.name))?;
        let stdin = guard
            .as_mut()
            .ok_or_else(|| format!("{} 未运行", self.name))?;
        let mut bytes = serde_json::to_vec(frame).map_err(|e| format!("JSON 编码失败：{e}"))?;
        bytes.push(b'\n');
        stdin
            .write_all(&bytes)
            .and_then(|_| stdin.flush())
            .map_err(|e| format!("写入 {} 失败：{e}", self.name))
    }

    pub async fn call(&self, method: &str, params: Value, timeout_secs: u64) -> Result<Value, String> {
        if !self.is_alive() {
            return Err(format!("{} 未运行", self.name));
        }
        let id = self.next_id.fetch_add(1, Ordering::Relaxed);
        let (tx, rx) = oneshot::channel();
        self.pending.insert(id, tx);

        let frame = json!({
            "id": id,
            "method": method,
            "params": if params.is_null() { json!({}) } else { params },
        });
        if let Err(e) = self.write_frame(&frame) {
            self.pending.resolve(id, Err(e.clone()));
            return Err(e);
        }

        match tokio::time::timeout(Duration::from_secs(timeout_secs), rx).await {
            Ok(Ok(res)) => res,
            Ok(Err(_)) => Err(format!("{} 连接中断", self.name)),
            Err(_) => {
                self.pending.resolve(id, Err("请求超时".to_string()));
                Err(format!("{} 请求超时 ({method})", self.name))
            }
        }
    }

    pub fn shutdown(&self) {
        if self.is_alive() {
            let id = self.next_id.fetch_add(1, Ordering::Relaxed);
            let _ = self.write_frame(&json!({ "id": id, "method": "shutdown", "params": {} }));
        }
        if let Ok(mut guard) = self.stdin.lock() {
            guard.take();
        }
        if let Ok(mut guard) = self.child.lock() {
            if let Some(mut child) = guard.take() {
                let deadline = std::time::Instant::now() + Duration::from_secs(3);
                loop {
                    match child.try_wait() {
                        Ok(Some(_)) => break,
                        Ok(None) if std::time::Instant::now() < deadline => {
                            std::thread::sleep(Duration::from_millis(60));
                        }
                        _ => {
                            let _ = child.kill();
                            let _ = child.wait();
                            break;
                        }
                    }
                }
            }
        }
        self.alive.store(false, Ordering::SeqCst);
    }
}

/// Manages the single unified Go 1.25 `sift-engine` sidecar process.
pub struct EngineHub {
    app: AppHandle,
    engine: Mutex<Option<Arc<NdjsonSidecar>>>,
    engine_error: Mutex<String>,
    ready_payload: Mutex<Option<Value>>,
}

impl EngineHub {
    pub fn new(app: AppHandle) -> Arc<Self> {
        Arc::new(Self {
            app,
            engine: Mutex::new(None),
            engine_error: Mutex::new(String::new()),
            ready_payload: Mutex::new(None),
        })
    }

    pub fn start_all(self: &Arc<Self>) {
        if let Err(e) = self.start_engine() {
            eprintln!("[EngineHub] sift-engine start error: {e}");
            if let Ok(mut s) = self.engine_error.lock() {
                *s = e.clone();
            }
            emit_routed(&self.app, "fatal", json!(e));
        }
    }

    fn start_engine(self: &Arc<Self>) -> Result<(), String> {
        if let Ok(e) = self.engine.lock() {
            if e.as_ref().is_some_and(|s| s.is_alive()) {
                return Ok(());
            }
        }
        let exe = resolve_engine_binary(&self.app)?;
        let mut cmd = Command::new(&exe);
        // Classic file I/O avoids mmap stale handle issues on Go 1.25 / anacrolix torrent v1.61
        cmd.env("TORRENT_STORAGE_DEFAULT_FILE_IO", "classic");

        let hub_weak = Arc::downgrade(self);
        let sidecar = NdjsonSidecar::spawn("sift-engine", cmd, self.app.clone(), move |ev, data| {
            if ev == "ready" {
                if let Some(hub) = hub_weak.upgrade() {
                    if let Ok(mut rp) = hub.ready_payload.lock() {
                        *rp = Some(data.clone());
                    }
                }
            }
        })?;

        if let Ok(mut g) = self.engine.lock() {
            *g = Some(sidecar);
        }
        if let Ok(mut err) = self.engine_error.lock() {
            err.clear();
        }
        Ok(())
    }

    pub fn restart_pan(self: &Arc<Self>) -> Result<(), String> {
        if let Ok(mut g) = self.engine.lock() {
            if let Some(old) = g.take() {
                old.shutdown();
            }
        }
        if let Ok(mut rp) = self.ready_payload.lock() {
            *rp = None;
        }
        self.start_engine()
    }

    async fn call_engine(&self, method: &str, params: Value, timeout_secs: u64) -> Result<Value, String> {
        for _ in 0..50 {
            let sidecar = self.engine.lock().ok().and_then(|g| g.clone());
            if let Some(s) = sidecar {
                if s.is_alive() {
                    return s.call(method, params, timeout_secs).await;
                }
                return Err(format!("Sift 引擎已停止：{}", s.last_error()));
            }
            tokio::time::sleep(Duration::from_millis(80)).await;
        }
        let err = self.engine_error.lock().map(|s| s.clone()).unwrap_or_default();
        Err(if err.is_empty() {
            "Sift 引擎未启动".to_string()
        } else {
            err
        })
    }

    pub async fn call_media(&self, method: &str, params: Value, timeout_secs: u64) -> Result<Value, String> {
        self.call_engine(method, params, timeout_secs).await
    }

    pub async fn call_pan(&self, method: &str, params: Value, timeout_secs: u64) -> Result<Value, String> {
        self.call_engine(method, params, timeout_secs).await
    }

    pub fn status(&self) -> EngineStatus {
        let engine = self.engine.lock().ok().and_then(|g| g.clone());
        let alive = engine.as_ref().is_some_and(|s| s.is_alive());
        let error = if alive {
            String::new()
        } else {
            self.engine_error
                .lock()
                .ok()
                .filter(|s| !s.is_empty())
                .map(|s| s.clone())
                .or_else(|| engine.as_ref().map(|s| s.last_error()))
                .unwrap_or_default()
        };
        let ready_payload = self.ready_payload.lock().ok().and_then(|g| g.clone());
        EngineStatus {
            media_alive: alive,
            pan_alive: alive,
            media_error: error.clone(),
            pan_error: error,
            ready_payload,
        }
    }

    pub fn shutdown_all(&self) {
        if let Some(eng) = self.engine.lock().ok().and_then(|mut g| g.take()) {
            eng.shutdown();
        }
    }
}

fn exe_name(stem: &str) -> String {
    if cfg!(target_os = "windows") {
        format!("{stem}.exe")
    } else {
        stem.to_string()
    }
}

fn find_repo_root() -> Option<PathBuf> {
    let mut candidates = Vec::new();
    if let Ok(dir) = std::env::current_dir() {
        candidates.push(dir);
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(p) = exe.parent() {
            candidates.push(p.to_path_buf());
        }
    }
    if let Some(manifest) = option_env!("CARGO_MANIFEST_DIR") {
        candidates.push(PathBuf::from(manifest));
    }

    for start in candidates {
        let mut cur: Option<&Path> = Some(start.as_path());
        for _ in 0..8 {
            if let Some(dir) = cur {
                if dir.join("pan").join("go.mod").is_file() {
                    return Some(dir.to_path_buf());
                }
                cur = dir.parent();
            }
        }
    }
    None
}

fn resolve_engine_binary(app: &AppHandle) -> Result<PathBuf, String> {
    let bin = exe_name("sift-engine");
    if let Ok(res_dir) = app.path().resource_dir() {
        let p = res_dir.join(&bin);
        if p.is_file() {
            return Ok(p);
        }
        let p2 = res_dir.join("bin").join(&bin);
        if p2.is_file() {
            return Ok(p2);
        }
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            let p = dir.join(&bin);
            if p.is_file() {
                return Ok(p);
            }
        }
    }
    if let Some(root) = find_repo_root() {
        let p = root.join("pan").join("bin").join(&bin);
        if p.is_file() {
            return Ok(p);
        }
    }
    Err("找不到 Sift 统一后台引擎（sift-engine）".to_string())
}
