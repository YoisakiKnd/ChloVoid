mod db;
mod models;
mod sync;

pub use models::{Memo, Note, NoteSummary, SearchHit, SyncIssue, SyncStatus};

use std::sync::{Arc, Mutex, MutexGuard, TryLockError};

use chrono::{SecondsFormat, Utc};
use models::{Action, Operation};
use reqwest::Url;
use rusqlite::Connection;
use sha2::{Digest, Sha256};
use uuid::Uuid;

uniffi::setup_scaffolding!();

const MAX_MARKDOWN: usize = 2 << 20;

#[derive(Debug, thiserror::Error, uniffi::Error)]
pub enum CoreError {
    #[error("{message}")]
    Invalid { message: String },
    #[error("local database: {message}")]
    Storage { message: String },
    #[error("network: {message}")]
    Offline { message: String },
    #[error("server returned HTTP {status}")]
    Http { status: u16 },
    #[error("sync response: {message}")]
    Protocol { message: String },
}

impl From<rusqlite::Error> for CoreError {
    fn from(error: rusqlite::Error) -> Self {
        Self::Storage {
            message: error.to_string(),
        }
    }
}

type Result<T> = std::result::Result<T, CoreError>;

#[derive(uniffi::Object)]
pub struct Core {
    database: Mutex<Connection>,
    sync_lock: Mutex<()>,
    remote: sync::Remote,
}

#[uniffi::export]
impl Core {
    #[uniffi::constructor]
    pub fn open(database_path: String, server_url: String, token: String) -> Result<Arc<Self>> {
        let url = server_address(&server_url)?;
        let remote = sync::Remote::new(url.clone(), token)?;
        let database = db::open(&database_path, url.as_str())?;
        Ok(Arc::new(Self {
            database: Mutex::new(database),
            sync_lock: Mutex::new(()),
            remote,
        }))
    }

    pub fn stage_photo(&self, jpeg: Vec<u8>) -> Result<String> {
        if !jpeg.starts_with(&[255, 216, 255]) || jpeg.len() > 20 << 20 {
            return Err(invalid("expected JPEG up to 20 MiB"));
        }
        let path = format!(
            "assets/{}/{}.jpg",
            Utc::now().format("%Y-%m"),
            Uuid::now_v7()
        );
        self.lock_database()?.execute(
            "INSERT INTO photos VALUES(?1,?2,0)",
            rusqlite::params![path, jpeg],
        )?;
        Ok(path)
    }

    pub fn read_photo(&self, path: String) -> Result<Vec<u8>> {
        use rusqlite::OptionalExtension;
        if !path.starts_with("assets/")
            || path.contains("..")
            || !path
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"-./".contains(&b))
        {
            return Err(invalid("invalid asset path"));
        }
        let cached = self
            .lock_database()?
            .query_row("SELECT data FROM photos WHERE path=?1", [&path], |r| {
                r.get(0)
            })
            .optional()?;
        if let Some(data) = cached {
            return Ok(data);
        }
        let data = self.remote.photo(&path, None)?;
        let db = self.lock_database()?;
        db.execute(
            "INSERT OR IGNORE INTO photos VALUES(?1,?2,1)",
            rusqlite::params![path, data],
        )?;
        db::trim_photos(&db, 128 << 20)?;
        Ok(data)
    }

    pub fn append_memo(&self, body: String) -> Result<Memo> {
        validate_markdown(&body)?;
        if body.trim().is_empty() {
            return Err(invalid("memo body is empty"));
        }
        let memo = Memo {
            id: Uuid::now_v7().to_string(),
            created_at: now(),
            body: body.replace("\r\n", "\n"),
        };
        self.queue(Operation {
            id: memo.id.clone(),
            action: Action::AppendMemo { memo: memo.clone() },
        })?;
        Ok(memo)
    }

    pub fn save_note(&self, path: String, content: String, base_sha256: String) -> Result<Note> {
        validate_path(&path)?;
        validate_markdown(&content)?;
        validate_hash(&base_sha256)?;
        let note = Note {
            path: path.clone(),
            sha256: digest(&content),
            content: content.clone(),
            updated_at: now(),
        };
        if note.sha256 == base_sha256 {
            return self
                .note(path)?
                .ok_or_else(|| invalid("note does not exist"));
        }
        self.queue(Operation {
            id: Uuid::now_v7().to_string(),
            action: Action::PutNote {
                path,
                content,
                base_sha256,
            },
        })?;
        Ok(note)
    }

    pub fn delete_note(&self, path: String, base_sha256: String) -> Result<()> {
        validate_path(&path)?;
        validate_hash(&base_sha256)?;
        self.queue(Operation {
            id: Uuid::now_v7().to_string(),
            action: Action::DeleteNote { path, base_sha256 },
        })
    }

    pub fn note(&self, path: String) -> Result<Option<Note>> {
        validate_path(&path)?;
        let database = self.lock_database()?;
        db::note(&database, &path)
    }

    pub fn notes(&self) -> Result<Vec<NoteSummary>> {
        let database = self.lock_database()?;
        db::note_summaries(&database)
    }

    pub fn memos(
        &self,
        before: Option<String>,
        tag: Option<String>,
        limit: u32,
    ) -> Result<Vec<Memo>> {
        if let Some(before) = before.as_deref() {
            validate_uuid(before)?;
        }
        let tag = tag.map(|value| value.trim().trim_start_matches('#').to_lowercase());
        let database = self.lock_database()?;
        db::memos(
            &database,
            before.as_deref(),
            limit.clamp(1, 200) as usize,
            |memo| {
                tag.as_ref()
                    .is_none_or(|tag| tags(&memo.body).any(|value| value.to_lowercase() == *tag))
            },
        )
    }

    pub fn search(&self, query: String, limit: u32) -> Result<Vec<SearchHit>> {
        let query = query.trim().to_lowercase();
        if query.is_empty() {
            return Ok(Vec::new());
        }
        let database = self.lock_database()?;
        let matches = |path: &str, content: &str| {
            let text = content.to_lowercase();
            let path = path.to_lowercase();
            query.split_whitespace().all(|term| {
                if let Some(tag) = term.strip_prefix('#') {
                    tags(&text).any(|value| tag == value)
                } else {
                    text.contains(term) || path.contains(term)
                }
            })
        };
        let mut results = Vec::new();
        let limit = limit.clamp(1, 200) as usize;
        for memo in db::memos(&database, None, limit, |memo| matches("", &memo.body))? {
            results.push(SearchHit {
                kind: "memo".into(),
                key: memo.id,
                snippet: memo.body.chars().take(200).collect(),
            });
        }
        if results.len() == limit {
            return Ok(results);
        }
        db::scan_notes(&database, |note| {
            if matches(&note.path, &note.content) {
                results.push(SearchHit {
                    kind: "note".into(),
                    key: note.path,
                    snippet: note.content.chars().take(200).collect(),
                });
            }
            results.len() < limit
        })?;
        Ok(results)
    }

    pub fn status(&self) -> Result<SyncStatus> {
        let syncing = match self.sync_lock.try_lock() {
            Ok(_) => false,
            Err(TryLockError::WouldBlock) => true,
            Err(TryLockError::Poisoned(_)) => return Err(storage_error("sync lock poisoned")),
        };
        let database = self.lock_database()?;
        db::status(&database, syncing)
    }

    pub fn issues(&self) -> Result<Vec<SyncIssue>> {
        let database = self.lock_database()?;
        db::issues(&database)
    }

    pub fn dismiss_issue(&self, operation_id: String) -> Result<()> {
        let database = self.lock_database()?;
        db::dismiss_issue(&database, &operation_id)
    }

    pub fn sync_now(&self) -> Result<SyncStatus> {
        {
            let _guard = self
                .sync_lock
                .lock()
                .map_err(|_| storage_error("sync lock poisoned"))?;
            self.exchange_pending()?;
            let db = self.lock_database()?;
            db::trim_photos(&db, 128 << 20)?;
        }
        self.status()
    }
}

impl Core {
    fn lock_database(&self) -> Result<MutexGuard<'_, Connection>> {
        self.database
            .lock()
            .map_err(|_| storage_error("database lock poisoned"))
    }

    fn queue(&self, operation: Operation) -> Result<()> {
        let database = self.lock_database()?;
        db::queue(&database, &operation, &now())
    }

    fn exchange_pending(&self) -> Result<()> {
        let ceiling = {
            let database = self.lock_database()?;
            db::outbox_ceiling(&database)?
        };
        loop {
            let (mut cursor, operations) = {
                let database = self.lock_database()?;
                (db::cursor(&database)?, db::batch(&database, ceiling)?)
            };
            // Never upload images belonging only to an unsaved draft.
            let batch =
                serde_json::to_string(&operations).map_err(|_| invalid("invalid outbox"))?;
            let paths = {
                let db = self.lock_database()?;
                let mut stmt =
                    db.prepare("SELECT path FROM photos WHERE uploaded=0 AND instr(?1,path)>0")?;
                stmt.query_map([batch], |r| r.get::<_, String>(0))?
                    .collect::<std::result::Result<Vec<_>, _>>()?
            };
            for path in paths {
                self.remote
                    .photo(&path, Some(self.read_photo(path.clone())?))?;
                self.lock_database()?
                    .execute("UPDATE photos SET uploaded=1 WHERE path=?1", [path])?;
            }
            let mut response = self.remote.exchange(&cursor, &operations)?;
            let outcomes = std::mem::take(&mut response.results);
            loop {
                let confirmed =
                    (!response.has_more).then_some((operations.as_slice(), outcomes.as_slice()));
                let applied = {
                    let mut database = self.lock_database()?;
                    db::apply(&mut database, &cursor, &response, confirmed, &now())?
                };
                if !applied || !response.has_more {
                    break;
                }
                cursor = response.cursor;
                response = self.remote.exchange(&cursor, &[])?;
            }
            let database = self.lock_database()?;
            if db::batch(&database, ceiling)?.is_empty() && !response.has_more {
                return Ok(());
            }
        }
    }
}

fn server_address(value: &str) -> Result<Url> {
    let url = Url::parse(value.trim()).map_err(|_| invalid("invalid server URL"))?;
    if !matches!(url.scheme(), "http" | "https")
        || url.host().is_none()
        || !url.username().is_empty()
        || url.password().is_some()
        || url.query().is_some()
        || url.fragment().is_some()
        || url.path() != "/"
    {
        return Err(invalid(
            "use the server origin, such as https://notes.example",
        ));
    }
    Ok(url)
}

pub(crate) fn validate_path(path: &str) -> Result<()> {
    let (area, tail) = path
        .split_once('/')
        .ok_or_else(|| invalid("invalid note path"))?;
    if !matches!(area, "projects" | "blog")
        || !tail.ends_with(".md")
        || path.len() > 1024
        || path.contains(['\\', ':'])
        || path.chars().any(char::is_control)
        || tail
            .split('/')
            .any(|p| p.is_empty() || p.starts_with('.') || p.len() > 255)
    {
        return Err(invalid("expected a Markdown path under projects/ or blog/"));
    }
    Ok(())
}

pub(crate) fn validate_uuid(value: &str) -> Result<()> {
    let parsed = Uuid::parse_str(value).map_err(|_| invalid("invalid UUIDv7"))?;
    if parsed.get_version_num() != 7
        || parsed.get_variant() != uuid::Variant::RFC4122
        || parsed.to_string() != value
    {
        return Err(invalid("expected a canonical UUIDv7"));
    }
    Ok(())
}

fn validate_markdown(content: &str) -> Result<()> {
    if content.len() > MAX_MARKDOWN || content.contains('\0') {
        return Err(invalid("Markdown must be UTF-8 and at most 2 MiB"));
    }
    Ok(())
}

fn validate_hash(hash: &str) -> Result<()> {
    if !hash.is_empty()
        && (hash.len() != 64 || !hash.bytes().all(|c| matches!(c, b'0'..=b'9' | b'a'..=b'f')))
    {
        return Err(invalid("invalid base SHA-256"));
    }
    Ok(())
}

fn tags(content: &str) -> impl Iterator<Item = &str> {
    content.split_whitespace().filter_map(|word| {
        let value = word.strip_prefix('#')?;
        let end = value
            .find(|c: char| !(c.is_alphanumeric() || c == '_' || c == '-'))
            .unwrap_or(value.len());
        (end > 0).then_some(&value[..end])
    })
}

pub(crate) fn digest(content: &str) -> String {
    format!("{:x}", Sha256::digest(content.as_bytes()))
}

pub(crate) fn now() -> String {
    Utc::now().to_rfc3339_opts(SecondsFormat::Millis, true)
}

fn invalid(message: &str) -> CoreError {
    CoreError::Invalid {
        message: message.into(),
    }
}

fn storage_error(message: &str) -> CoreError {
    CoreError::Storage {
        message: message.into(),
    }
}

fn protocol(message: String) -> CoreError {
    CoreError::Protocol { message }
}
