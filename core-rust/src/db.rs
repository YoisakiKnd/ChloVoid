use std::{collections::BTreeMap, time::Duration};

use rusqlite::{Connection, OptionalExtension, TransactionBehavior, params};
use serde::{Serialize, de::DeserializeOwned};

use crate::models::{Action, Operation, Outcome};
use crate::sync::Response;
use crate::{
    Memo, Note, NoteSummary, Result, SyncIssue, SyncStatus, digest, invalid, protocol,
    storage_error,
};

const SCHEMA: &str = "
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS notes (path TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS memos (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sync_outbox (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE,
  target TEXT NOT NULL,
  data TEXT NOT NULL,
  queued_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS sync_outbox_target ON sync_outbox(target,seq);
CREATE TABLE IF NOT EXISTS sync_issues (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL,
  path TEXT,
  conflict_path TEXT,
  local_content TEXT,
  message TEXT
);
PRAGMA user_version=1;";

pub(crate) fn open(path: &str, origin: &str) -> Result<Connection> {
    let mut db = Connection::open(path)?;
    db.busy_timeout(Duration::from_secs(5))?;
    db.execute_batch("PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA cache_size=-2048; PRAGMA wal_autocheckpoint=512;")?;
    let version: u32 = db.query_row("PRAGMA user_version", [], |row| row.get(0))?;
    if version > 1 {
        return Err(storage_error(
            "database was created by a newer ChloVoid version",
        ));
    }
    let tx = db.transaction_with_behavior(TransactionBehavior::Immediate)?;
    if version == 0 {
        tx.execute_batch(SCHEMA)?;
    }
    tx.execute(
        "INSERT OR IGNORE INTO settings(key,value) VALUES('origin',?1)",
        [origin],
    )?;
    if setting(&tx, "origin")?.as_deref() != Some(origin) {
        return Err(invalid(
            "this local cache is paired with a different server URL",
        ));
    }
    tx.execute_batch("CREATE TABLE IF NOT EXISTS photos(path TEXT PRIMARY KEY, data BLOB NOT NULL, uploaded INTEGER NOT NULL)")?;
    tx.commit()?;
    Ok(db)
}

fn to_json(value: &impl Serialize) -> Result<String> {
    serde_json::to_string(value).map_err(|e| storage_error(&e.to_string()))
}

fn from_db<T: DeserializeOwned>(json: &str) -> Result<T> {
    serde_json::from_str(json).map_err(|e| storage_error(&e.to_string()))
}

fn setting(db: &Connection, key: &str) -> Result<Option<String>> {
    Ok(db
        .query_row("SELECT value FROM settings WHERE key=?1", [key], |r| {
            r.get(0)
        })
        .optional()?)
}

fn set(db: &Connection, key: &str, value: &str) -> Result<()> {
    db.execute(
        "INSERT INTO settings(key,value) VALUES(?1,?2)
         ON CONFLICT(key) DO UPDATE SET value=excluded.value",
        params![key, value],
    )?;
    Ok(())
}

pub(crate) fn cursor(db: &Connection) -> Result<String> {
    Ok(setting(db, "cursor")?.unwrap_or_default())
}

pub(crate) fn queue(db: &Connection, op: &Operation, queued_at: &str) -> Result<()> {
    db.execute(
        "INSERT INTO sync_outbox(id,target,data,queued_at) VALUES(?1,?2,?3,?4)",
        params![op.id, op.action.key(), to_json(op)?, queued_at],
    )?;
    Ok(())
}

pub(crate) fn outbox_ceiling(db: &Connection) -> Result<i64> {
    Ok(
        db.query_row("SELECT COALESCE(MAX(seq), 0) FROM sync_outbox", [], |r| {
            r.get(0)
        })?,
    )
}

pub(crate) fn batch(db: &Connection, ceiling: i64) -> Result<Vec<Operation>> {
    let mut statement =
        db.prepare("SELECT data FROM sync_outbox WHERE seq<=?1 ORDER BY seq LIMIT 50")?;
    let mut rows = statement.query([ceiling])?;
    let mut bytes = 0;
    let mut operations = Vec::new();
    while let Some(row) = rows.next()? {
        let json: String = row.get(0)?;
        bytes += json.len() + 1;
        if bytes > (15 << 20) {
            break;
        }
        operations.push(from_db(&json)?);
    }
    Ok(operations)
}

pub(crate) fn apply(
    db: &mut Connection,
    expected_cursor: &str,
    response: &Response,
    confirmed: Option<(&[Operation], &[Outcome])>,
    synced_at: &str,
) -> Result<bool> {
    let tx = db.transaction_with_behavior(TransactionBehavior::Immediate)?;
    if cursor(&tx)? != expected_cursor {
        return Ok(false);
    }
    if response.reset {
        tx.execute_batch("DELETE FROM notes; DELETE FROM memos;")?;
    }
    for item in &response.changes {
        let (table, key_column) = match item.kind.as_str() {
            "note" => ("notes", "path"),
            "memo" => ("memos", "id"),
            _ => return Err(protocol(format!("unsupported change type {}", item.kind))),
        };
        if item.value.is_null() {
            tx.execute(
                &format!("DELETE FROM {table} WHERE {key_column}=?1"),
                [&item.key],
            )?;
            continue;
        }
        validate_change(item.kind.as_str(), &item.key, &item.value)?;
        tx.execute(
            &format!(
                "INSERT INTO {table}({key_column},data) VALUES(?1,?2)
                      ON CONFLICT({key_column}) DO UPDATE SET data=excluded.data"
            ),
            params![item.key, item.value.to_string()],
        )?;
    }
    for (op, outcome) in confirmed
        .into_iter()
        .flat_map(|(ops, outcomes)| ops.iter().zip(outcomes))
    {
        if outcome.status != "ok" {
            let (path, local_content) = match &op.action {
                Action::AppendMemo { memo } => (None, Some(memo.body.as_str())),
                Action::PutNote { path, content, .. } => {
                    (Some(path.as_str()), Some(content.as_str()))
                }
                Action::DeleteNote { path, .. } => (Some(path.as_str()), None),
            };
            tx.execute(
                "INSERT OR IGNORE INTO sync_issues(id,status,path,conflict_path,local_content,message)
                 VALUES(?1,?2,?3,?4,?5,?6)",
                params![op.id, outcome.status, path, outcome.conflict_path, local_content, outcome.message],
            )?;
        }
        tx.execute("DELETE FROM sync_outbox WHERE id=?1", [&op.id])?;
    }
    set(&tx, "cursor", &response.cursor)?;
    if !response.has_more {
        set(&tx, "last_synced_at", synced_at)?;
    }
    tx.commit()?;
    Ok(true)
}

fn validate_change(kind: &str, key: &str, value: &serde_json::Value) -> Result<()> {
    let decode_error = |e: serde_json::Error| protocol(e.to_string());
    let valid = if kind == "note" {
        let note: Note = serde_json::from_value(value.clone()).map_err(decode_error)?;
        note.path == key
            && note.sha256 == digest(&note.content)
            && crate::validate_path(key).is_ok()
    } else {
        let memo: Memo = serde_json::from_value(value.clone()).map_err(decode_error)?;
        memo.id == key && crate::validate_uuid(key).is_ok()
    };
    if !valid {
        return Err(protocol(format!("invalid {kind} identity or content hash")));
    }
    Ok(())
}

fn put_view(op: Operation, queued_at: String) -> Option<Note> {
    match op.action {
        Action::PutNote { path, content, .. } => Some(Note {
            path,
            sha256: digest(&content),
            updated_at: queued_at,
            content,
        }),
        _ => None,
    }
}

pub(crate) fn note(db: &Connection, path: &str) -> Result<Option<Note>> {
    let pending: Option<(String, String)> = db
        .query_row(
            "SELECT data,queued_at FROM sync_outbox WHERE target=?1 ORDER BY seq DESC LIMIT 1",
            [path],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .optional()?;
    if let Some((data, time)) = pending {
        return Ok(put_view(from_db(&data)?, time));
    }
    let json: Option<String> = db
        .query_row("SELECT data FROM notes WHERE path=?1", [path], |row| {
            row.get(0)
        })
        .optional()?;
    json.as_deref().map(from_db).transpose()
}

// Fetch one body at a time, overlaying unsent writes without holding the entire vault.
pub(crate) fn scan_notes(db: &Connection, mut visit: impl FnMut(Note) -> bool) -> Result<()> {
    let mut statement=db.prepare("SELECT path FROM notes UNION SELECT target FROM sync_outbox WHERE target LIKE '_%/%' ORDER BY 1")?;
    let mut rows = statement.query([])?;
    while let Some(row) = rows.next()? {
        let path: String = row.get(0)?;
        if let Some(item) = note(db, &path)? {
            if !visit(item) {
                break;
            }
        }
    }
    Ok(())
}

// Only acknowledged photos are expendable. Local-only originals and unsent
// drafts must never be evicted, even if the cache is over budget.
pub(crate) fn trim_photos(db: &Connection, budget: i64) -> Result<()> {
    db.execute(
        "DELETE FROM photos WHERE uploaded=1 AND rowid IN (
 SELECT id FROM (SELECT rowid AS id, sum(length(data)) OVER (ORDER BY rowid DESC) AS total
 FROM photos WHERE uploaded=1) WHERE total>?1)",
        [budget],
    )?;
    Ok(())
}

pub(crate) fn note_summaries(db: &Connection) -> Result<Vec<NoteSummary>> {
    let mut current = BTreeMap::new();
    let mut statement =
        db.prepare("SELECT path, data->>'sha256', data->>'updated_at' FROM notes")?;
    for row in statement.query_map([], |r| {
        Ok(NoteSummary {
            path: r.get(0)?,
            sha256: r.get(1)?,
            updated_at: r.get(2)?,
        })
    })? {
        let note = row?;
        current.insert(note.path.clone(), note);
    }
    overlay_notes(db, current)
}

fn overlay_notes<T: From<Note>>(
    db: &Connection,
    mut current: BTreeMap<String, T>,
) -> Result<Vec<T>> {
    let mut statement =
        db.prepare("SELECT data,queued_at FROM sync_outbox WHERE target LIKE '_%/%' ORDER BY seq")?;
    for row in statement.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))? {
        let (data, time) = row?;
        let op: Operation = from_db(&data)?;
        let key = op.action.key().to_owned();
        if let Some(note) = put_view(op, time) {
            current.insert(key, note.into());
        } else {
            current.remove(&key);
        }
    }
    Ok(current.into_values().collect())
}

pub(crate) fn memos(
    db: &Connection,
    before: Option<&str>,
    limit: usize,
    mut matches: impl FnMut(&Memo) -> bool,
) -> Result<Vec<Memo>> {
    // Canonical UUIDs start with a hexadecimal digit, so tilde sorts after all IDs.
    let mut statement = db.prepare(
        "SELECT id, data FROM memos WHERE id<?1
         AND NOT EXISTS (SELECT 1 FROM sync_outbox WHERE target=memos.id)
         UNION ALL
         SELECT target, data->'memo' FROM sync_outbox WHERE id<?1 AND target=id
         ORDER BY id DESC",
    )?;
    let mut rows = statement.query([before.unwrap_or("~")])?;
    let mut result = Vec::new();
    while let Some(row) = rows.next()? {
        let memo = from_db(&row.get::<_, String>(1)?)?;
        if matches(&memo) {
            result.push(memo);
            if result.len() == limit {
                break;
            }
        }
    }
    Ok(result)
}

pub(crate) fn status(db: &Connection, syncing: bool) -> Result<SyncStatus> {
    Ok(SyncStatus {
        pending: db.query_row("SELECT COUNT(*) FROM sync_outbox", [], |r| r.get(0))?,
        issues: db.query_row("SELECT COUNT(*) FROM sync_issues", [], |r| r.get(0))?,
        syncing,
        last_synced_at: setting(db, "last_synced_at")?,
    })
}

pub(crate) fn issues(db: &Connection) -> Result<Vec<SyncIssue>> {
    let mut statement = db.prepare(
        "SELECT id,status,path,conflict_path,local_content,message FROM sync_issues ORDER BY seq DESC",
    )?;
    let rows = statement.query_map([], |r| {
        Ok(SyncIssue {
            operation_id: r.get(0)?,
            status: r.get(1)?,
            path: r.get(2)?,
            conflict_path: r.get(3)?,
            local_content: r.get(4)?,
            message: r.get(5)?,
        })
    })?;
    Ok(rows.collect::<rusqlite::Result<_>>()?)
}

pub(crate) fn dismiss_issue(db: &Connection, operation_id: &str) -> Result<()> {
    db.execute("DELETE FROM sync_issues WHERE id=?1", [operation_id])?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn trimming_only_removes_uploaded_images() {
        let db = open(":memory:", "http://127.0.0.1").unwrap();
        db.execute_batch("INSERT INTO photos VALUES('draft',zeroblob(30),0),('old',zeroblob(20),1),('new',zeroblob(20),1)").unwrap();
        trim_photos(&db, 25).unwrap();
        let remaining: String = db
            .query_row(
                "SELECT group_concat(path,',') FROM (SELECT path FROM photos ORDER BY path)",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(remaining, "draft,new");
    }
}
