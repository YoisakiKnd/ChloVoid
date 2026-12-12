use serde_yaml::Value;
use sha2::{Digest, Sha256};
use std::{
    fs, io,
    path::{Path, PathBuf},
    process::Command,
};

pub fn digest(bytes: &[u8]) -> String {
    format!("{:x}", Sha256::digest(bytes))
}

pub fn collect(root: &Path) -> io::Result<Vec<PathBuf>> {
    fn visit(dir: &Path, files: &mut Vec<PathBuf>) -> io::Result<()> {
        for entry in fs::read_dir(dir)? {
            let item = entry?;
            let kind = item.file_type()?;
            if item.file_name().to_string_lossy().starts_with('.') {
                continue;
            }
            if kind.is_dir() {
                visit(&item.path(), files)?
            }
            if kind.is_file() && item.path().extension().is_some_and(|e| e == "md") {
                files.push(item.path())
            }
        }
        Ok(())
    }
    let mut result = vec![];
    if root.is_dir() {
        visit(root, &mut result)?
    } else if root.extension().is_some_and(|e| e == "md") && root.is_file() {
        result.push(root.to_owned())
    }
    result.sort();
    Ok(result)
}

pub fn write_local(path: &Path, base: &str, source: &str) -> io::Result<()> {
    if path.is_symlink() || digest(&fs::read(path)?) != base {
        return Err(io::Error::other(
            "文件已被其他程序修改，请先备份草稿并重新打开",
        ));
    }
    write_atomic(path, source.as_bytes())
}

pub fn write_atomic(path: &Path, bytes: &[u8]) -> io::Result<()> {
    use std::io::Write;
    let tmp = path.with_extension(format!("{}.tmp", std::process::id()));
    let mut f = fs::OpenOptions::new()
        .create_new(true)
        .write(true)
        .open(&tmp)?;
    let result = (|| {
        if let Ok(meta) = fs::metadata(path) {
            f.set_permissions(meta.permissions())?
        }
        f.write_all(bytes)?;
        f.sync_all()?;
        drop(f);
        fs::rename(&tmp, path)
    })();
    if result.is_err() {
        let _ = fs::remove_file(tmp);
    }
    result
}

pub fn diff(path: &Path) -> Result<String, String> {
    let dir = path.parent().ok_or("缺少目录")?;
    let output = Command::new("git")
        .current_dir(dir)
        .args(["diff", "--no-ext-diff", "--no-textconv", "HEAD~1", "--"])
        .arg(path.file_name().unwrap())
        .output()
        .map_err(|e| e.to_string())?;
    if !output.status.success() {
        return Err("需要有至少两次提交的 Git 目录".into());
    }
    let diff = String::from_utf8_lossy(&output.stdout);
    Ok(if diff.is_empty() {
        "与上次提交前一致".into()
    } else {
        diff.into()
    })
}

pub fn frontmatter(source: &str) -> Option<(Value, &str)> {
    let (raw, body) = source.strip_prefix("---\n")?.split_once("\n---\n")?;
    Some((serde_yaml::from_str(raw).ok()?, body))
}
pub fn change(source: &str, key: &str, value: &str) -> Option<String> {
    let (mut data, body) = frontmatter(source)?;
    if !data.is_mapping() {
        return None;
    }
    data[key] = match key {
        "draft" => Value::Bool(value == "true"),
        "tags" => Value::Sequence(
            value
                .split(',')
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(|t| Value::String(t.into()))
                .collect(),
        ),
        _ => Value::String(value.into()),
    };
    Some(format!(
        "---\n{}---\n{}",
        serde_yaml::to_string(&data).ok()?,
        body
    ))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn yaml_preserves_other_fields() {
        let s = "---\ntitle: A\nextra: 3\n---\n# Body";
        let updated = change(s, "tags", "one, two").unwrap();
        let (meta, body) = frontmatter(&updated).unwrap();
        assert_eq!(meta["extra"], 3);
        assert_eq!(meta["tags"][1], "two");
        assert_eq!(body, "# Body");
    }
    #[test]
    fn refuses_external_change() {
        let dir = std::env::temp_dir().join(format!("cv-{}.md", std::process::id()));
        fs::write(&dir, "external").unwrap();
        assert!(write_local(&dir, &digest(b"old"), "mine").is_err());
        assert_eq!(fs::read_to_string(&dir).unwrap(), "external");
        fs::remove_file(dir).unwrap();
    }
}

// Windows bound Markdown layout work even for a single multi-megabyte paragraph.
// Prefer breaking at blank lines, falling back to a UTF-8 boundary.
pub fn pages(body: &str) -> Vec<std::ops::Range<usize>> {
    const SIZE: usize = 48 * 1024;
    let mut pages = Vec::new();
    let mut start = 0;
    while body.len() - start > SIZE {
        let end = body.floor_char_boundary(start + SIZE);
        let span = &body[start..end];
        let n = span
            .rfind("\n\n")
            .filter(|&i| i > SIZE / 2)
            .map_or(span.len(), |i| i + 2);
        pages.push(start..start + n);
        start += n;
    }
    pages.push(start..body.len());
    pages
}

#[test]
fn preview_covers_large_multibyte_source_without_loss() {
    let body = "笔记🌱\n\n".repeat(160000);
    let p = pages(&body);
    assert!(p.len() > 20);
    assert!(p.iter().all(|r| r.len() <= 48 * 1024));
    assert_eq!(p.into_iter().map(|r| &body[r]).collect::<String>(), body);
}
