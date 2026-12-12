use std::env;
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::thread::sleep;
use std::time::{Duration, Instant};

use chlovoid_core::{Core, CoreError};
use tempfile::TempDir;

const TOKEN: &str = "integration-test-token";
const PATH: &str = "projects/atlas/notes.md";

struct Server(Child);

impl Server {
    fn start(binary: &Path, sandbox: &Path, address: SocketAddr) -> Self {
        let server = Self(
            Command::new(binary)
                .env("CHLOVOID_TOKEN", TOKEN)
                .arg("-listen")
                .arg(address.to_string())
                .arg("-vault")
                .arg(sandbox.join("vault"))
                .arg("-state")
                .arg(sandbox.join("state"))
                .stdout(Stdio::null())
                .spawn()
                .expect("start Go server"),
        );
        let deadline = Instant::now() + Duration::from_secs(5);
        while TcpStream::connect_timeout(&address, Duration::from_millis(100)).is_err() {
            assert!(Instant::now() < deadline, "Go server did not become ready");
            sleep(Duration::from_millis(20));
        }
        server
    }
}

impl Drop for Server {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

fn core(sandbox: &TempDir, name: &str, origin: &str) -> std::sync::Arc<Core> {
    Core::open(
        sandbox.path().join(name).to_str().unwrap().to_owned(),
        origin.to_owned(),
        TOKEN.into(),
    )
    .unwrap()
}

#[test]
fn local_cache_restores_pending_writes_without_network() {
    let sandbox = TempDir::new().unwrap();
    let origin = "http://127.0.0.1:1";
    let client = core(&sandbox, "offline.sqlite", origin);
    let memo = client.append_memo("可离线记录 #草稿".into()).unwrap();
    let note = client
        .save_note(PATH.into(), "first".into(), String::new())
        .unwrap();
    client
        .save_note(PATH.into(), "second".into(), note.sha256)
        .unwrap();
    drop(client);

    let client = core(&sandbox, "offline.sqlite", origin);
    assert_eq!(client.status().unwrap().pending, 3);
    assert_eq!(client.memos(None, Some("草稿".into()), 5).unwrap(), [memo]);
    assert_eq!(client.note(PATH.into()).unwrap().unwrap().content, "second");
    assert!(matches!(
        Core::open(
            sandbox
                .path()
                .join("offline.sqlite")
                .to_str()
                .unwrap()
                .to_owned(),
            "http://127.0.0.1:2".into(),
            TOKEN.into(),
        ),
        Err(CoreError::Invalid { .. })
    ));
}

#[test]
#[ignore = "run make test-core to start the real Go backend"]
fn sync_to_go_after_offline_restart_and_preserve_conflicts() {
    let binary: PathBuf = env::var_os("CHLOVOID_SERVER")
        .expect("CHLOVOID_SERVER must point to the compiled Go server")
        .into();
    let sandbox = TempDir::new().unwrap();
    let socket = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = socket.local_addr().unwrap();
    drop(socket);
    let origin = format!("http://{address}");
    let server = Server::start(&binary, sandbox.path(), address);
    let client = core(&sandbox, "local.sqlite", &origin);
    let peer = core(&sandbox, "peer.sqlite", &origin);
    client
        .save_note(PATH.into(), "baseline".into(), String::new())
        .unwrap();
    assert_eq!(client.sync_now().unwrap().pending, 0);
    peer.sync_now().unwrap();

    drop(server);
    let start_hash = client.note(PATH.into()).unwrap().unwrap().sha256;
    let edited = client
        .save_note(PATH.into(), "offline edit".into(), start_hash)
        .unwrap();
    client
        .save_note(PATH.into(), "edited twice offline".into(), edited.sha256)
        .unwrap();
    // More than one push and pull page.
    for i in 0..70 {
        client
            .append_memo(format!("断网记录 {i} #offline"))
            .unwrap();
    }
    assert!(matches!(client.sync_now(), Err(CoreError::Offline { .. })));
    assert_eq!(client.status().unwrap().pending, 72);
    drop(client);

    let client = core(&sandbox, "local.sqlite", &origin);
    assert_eq!(client.memos(None, None, 100).unwrap().len(), 70);
    assert_eq!(
        client.note(PATH.into()).unwrap().unwrap().content,
        "edited twice offline"
    );
    let server = Server::start(&binary, sandbox.path(), address);
    assert_eq!(client.sync_now().unwrap().pending, 0);
    assert_eq!(client.sync_now().unwrap().issues, 0);
    peer.sync_now().unwrap();
    assert_eq!(
        peer.memos(None, Some("offline".into()), 100).unwrap().len(),
        70
    );
    let peer_note = peer.note(PATH.into()).unwrap().unwrap();
    assert_eq!(peer_note.content, "edited twice offline");

    client
        .save_note(
            PATH.into(),
            "client's change".into(),
            peer_note.sha256.clone(),
        )
        .unwrap();
    peer.save_note(PATH.into(), "peer's change".into(), peer_note.sha256)
        .unwrap();
    peer.sync_now().unwrap();
    assert_eq!(client.sync_now().unwrap().issues, 1);
    let issue = client.issues().unwrap().pop().unwrap();
    assert_eq!(issue.status, "conflict");
    assert_eq!(issue.local_content.as_deref(), Some("client's change"));
    let conflict = issue.conflict_path.unwrap();
    assert_eq!(
        client.note(conflict.clone()).unwrap().unwrap().content,
        "client's change"
    );
    let live = client.note(PATH.into()).unwrap().unwrap();
    assert_eq!(live.content, "peer's change");
    client.delete_note(PATH.into(), live.sha256).unwrap();
    client.sync_now().unwrap();
    peer.sync_now().unwrap();
    assert!(peer.note(PATH.into()).unwrap().is_none());
    assert!(peer.note(conflict).unwrap().is_some());

    drop(server);
    let state = sandbox.path().join("state/index.sqlite");
    std::fs::remove_file(state).unwrap();
    let _server = Server::start(&binary, sandbox.path(), address);
    assert_eq!(peer.sync_now().unwrap().pending, 0);
    assert_eq!(peer.memos(None, None, 100).unwrap().len(), 70);
}

#[test]
#[ignore = "needs Go"]
fn photos_wait_for_saved_memo() {
    let binary: PathBuf = env::var_os("CHLOVOID_SERVER").unwrap().into();
    let dir = TempDir::new().unwrap();
    let addr = TcpListener::bind("127.0.0.1:0")
        .unwrap()
        .local_addr()
        .unwrap();
    let url = format!("http://{addr}");
    let a = core(&dir, "a", &url);
    let bytes = vec![255, 216, 255, 1];
    let photo = a.stage_photo(bytes.clone()).unwrap();
    let draft = a.stage_photo(bytes.clone()).unwrap();
    a.append_memo(format!("![img](../{photo})")).unwrap();
    drop(a);
    let _server = Server::start(&binary, dir.path(), addr);
    core(&dir, "a", &url).sync_now().unwrap();
    let b = core(&dir, "b", &url);
    assert_eq!(b.read_photo(photo).unwrap(), bytes);
    assert!(b.read_photo(draft).is_err());
}
