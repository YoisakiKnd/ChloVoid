use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, uniffi::Record)]
pub struct Note {
    pub path: String,
    pub sha256: String,
    pub updated_at: String,
    pub content: String,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, uniffi::Record)]
pub struct Memo {
    pub id: String,
    pub created_at: String,
    pub body: String,
}

#[derive(Clone, Debug, PartialEq, Eq, uniffi::Record)]
pub struct NoteSummary {
    pub path: String,
    pub sha256: String,
    pub updated_at: String,
}

impl From<Note> for NoteSummary {
    fn from(note: Note) -> Self {
        Self {
            path: note.path,
            sha256: note.sha256,
            updated_at: note.updated_at,
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq, uniffi::Record)]
pub struct SyncStatus {
    pub pending: u64,
    pub issues: u64,
    pub syncing: bool,
    pub last_synced_at: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq, uniffi::Record)]
pub struct SyncIssue {
    pub operation_id: String,
    pub status: String,
    pub path: Option<String>,
    pub conflict_path: Option<String>,
    pub local_content: Option<String>,
    pub message: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq, uniffi::Record)]
pub struct SearchHit {
    pub kind: String,
    pub key: String,
    pub snippet: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub(crate) struct Operation {
    pub id: String,
    #[serde(flatten)]
    pub action: Action,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub(crate) enum Action {
    AppendMemo {
        memo: Memo,
    },
    PutNote {
        path: String,
        content: String,
        base_sha256: String,
    },
    DeleteNote {
        path: String,
        base_sha256: String,
    },
}

impl Action {
    pub fn key(&self) -> &str {
        match self {
            Self::AppendMemo { memo } => &memo.id,
            Self::PutNote { path, .. } | Self::DeleteNote { path, .. } => path,
        }
    }
}

#[derive(Debug, Deserialize)]
pub(crate) struct Outcome {
    pub id: String,
    pub status: String,
    pub conflict_path: Option<String>,
    pub message: Option<String>,
}
