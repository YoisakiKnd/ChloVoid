use std::time::Duration;

use reqwest::{Url, blocking::Client, header, redirect};
use serde::{Deserialize, Serialize};
use serde_json::Value;

use crate::models::{Operation, Outcome};
use crate::{CoreError, Result, invalid, protocol};

pub(crate) struct Remote {
    client: Client,
    endpoint: Url,
    credentials: header::HeaderValue,
}

#[derive(Serialize)]
struct Exchange<'a> {
    cursor: &'a str,
    operations: &'a [Operation],
}

#[derive(Deserialize)]
pub(crate) struct Response {
    pub cursor: String,
    pub has_more: bool,
    pub reset: bool,
    pub results: Vec<Outcome>,
    pub changes: Vec<Change>,
}

#[derive(Deserialize)]
pub(crate) struct Change {
    pub kind: String,
    pub key: String,
    pub value: Value,
}

impl Remote {
    pub fn new(url: Url, token: String) -> Result<Self> {
        let token = token.trim();
        if token.is_empty() || token.chars().any(char::is_whitespace) {
            return Err(invalid("invalid Bearer token"));
        }
        let mut credentials = header::HeaderValue::from_str(&format!("Bearer {token}"))
            .map_err(|_| invalid("invalid Bearer token"))?;
        credentials.set_sensitive(true);
        let client = Client::builder()
            .redirect(redirect::Policy::none())
            .connect_timeout(Duration::from_secs(4))
            .timeout(Duration::from_secs(30))
            .build()
            .map_err(network_error)?;
        let endpoint = url
            .join("api/sync")
            .map_err(|_| invalid("invalid sync endpoint URL"))?;
        Ok(Self {
            client,
            endpoint,
            credentials,
        })
    }

    pub fn exchange(&self, cursor: &str, operations: &[Operation]) -> Result<Response> {
        let response = self
            .client
            .post(self.endpoint.clone())
            .header(header::AUTHORIZATION, self.credentials.clone())
            .json(&Exchange { cursor, operations })
            .send()
            .map_err(network_error)?;
        if !response.status().is_success() {
            return Err(CoreError::Http {
                status: response.status().as_u16(),
            });
        }
        let result: Response = response.json().map_err(|e| {
            if e.is_decode() {
                protocol(e.to_string())
            } else {
                network_error(e)
            }
        })?;
        if result.cursor.is_empty()
            || (result.has_more && result.cursor == cursor)
            || result.results.len() != operations.len()
            || result.results.iter().zip(operations).any(|(outcome, op)| {
                outcome.id != op.id
                    || !matches!(outcome.status.as_str(), "ok" | "conflict" | "invalid")
            })
        {
            return Err(protocol("inconsistent cursor or operation results".into()));
        }
        Ok(result)
    }
}

fn network_error(error: reqwest::Error) -> CoreError {
    CoreError::Offline {
        message: error.without_url().to_string(),
    }
}

impl Remote {
    pub fn photo(&self, path: &str, bytes: Option<Vec<u8>>) -> Result<Vec<u8>> {
        let url = self
            .endpoint
            .join(path)
            .map_err(|_| invalid("invalid image URL"))?;
        let upload = bytes.is_some();
        let request = match bytes {
            Some(data) => self
                .client
                .put(url)
                .header(header::CONTENT_TYPE, "image/jpeg")
                .body(data),
            None => self.client.get(url),
        };
        let response = request
            .header(header::AUTHORIZATION, self.credentials.clone())
            .send()
            .map_err(network_error)?;
        if !response.status().is_success() {
            return Err(CoreError::Http {
                status: response.status().as_u16(),
            });
        }
        if upload {
            return Ok(vec![]);
        }
        use std::io::Read;
        let mut bytes = Vec::new();
        response
            .take((20 << 20) + 1)
            .read_to_end(&mut bytes)
            .map_err(|_| invalid("incomplete image"))?;
        if bytes.len() > 20 << 20 {
            return Err(invalid("oversized image"));
        }
        Ok(bytes)
    }
}
