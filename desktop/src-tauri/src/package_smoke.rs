use crate::{sidecar::EngineHub, AppState};
use serde::Deserialize;
use serde_json::{json, Value};
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;
use tauri::{AppHandle, Manager};

#[derive(Deserialize)]
struct Fixture {
    url: String,
    download_dir: PathBuf,
    report: PathBuf,
}

// Only the CI package enables this feature. The frontend's window_ready
// command proves the bundled WebView rendered and ran the application.
pub fn on_window_ready(app: &AppHandle) {
    static STARTED: AtomicBool = AtomicBool::new(false);
    let Ok(config) = std::env::var("SIFT_PACKAGE_SMOKE") else {
        return;
    };
    if STARTED.swap(true, Ordering::Relaxed) {
        return;
    }
    let fixture: Fixture = serde_json::from_str(&config).expect("parse package smoke fixture");
    let hub = app.state::<AppState>().hub.clone();
    tauri::async_runtime::spawn(async move {
        let report = match exercise(&hub, &fixture).await {
            Ok(result) => result,
            Err(error) => json!({ "error": error }),
        };
        let temporary = fixture.report.with_extension("tmp");
        let result = std::fs::write(&temporary, report.to_string())
            .and_then(|_| std::fs::rename(&temporary, &fixture.report));
        if let Err(error) = result {
            eprintln!("package smoke report: {error}");
        }
    });
}

async fn exercise(hub: &EngineHub, fixture: &Fixture) -> Result<Value, String> {
    let paths = hub.call_media("runtimeStatus", Value::Null, 15).await?;
    let added = hub
        .call_pan(
            "addDirect",
            json!({ "urls": [&fixture.url], "saveDir": &fixture.download_dir }),
            15,
        )
        .await?;
    let id = added["added"][0]["id"]
        .as_str()
        .ok_or_else(|| format!("did not queue the fixture: {added}"))?;

    for _ in 0..120 {
        let tasks = hub.call_pan("listTasks", Value::Null, 5).await?;
        if let Some(task) = tasks
            .as_array()
            .and_then(|tasks| tasks.iter().find(|task| task["id"] == id))
        {
            match task["status"].as_str() {
                Some("failed") => return Err(format!("fixture download failed: {}", task["error"])),
                Some("completed") => {
                    let path = task["filePath"].as_str().ok_or("download path is missing")?;
                    let directory = std::path::Path::new(path)
                        .parent()
                        .ok_or("download directory is missing")?;
                    let opened = hub
                        .call_media("openPath", json!({ "path": directory }), 10)
                        .await?;
                    if opened != true {
                        return Err("could not open the downloaded file's directory".into());
                    }
                    return Ok(json!({ "paths": paths, "file": path }));
                }
                _ => {}
            }
        }
        tokio::time::sleep(Duration::from_millis(250)).await;
    }
    Err("timed out waiting for the fixture download".into())
}
