mod files;
#[cfg(any(target_os = "macos", target_os = "windows"))]
mod native;

use chlovoid_core::Core;
use iced::{
    Element,
    Length::Fill,
    Subscription, Task, Theme,
    keyboard::{Key, key::Named},
    widget::{
        button, checkbox, column, container, markdown, row, scrollable, text, text_editor,
        text_input,
    },
    window,
};
use std::{
    env, fs,
    path::PathBuf,
    sync::Arc,
    time::{Duration, Instant},
};
use text_editor::{Binding, Motion};

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let url = env::var("CHLOVOID_URL").unwrap_or_else(|_| "http://127.0.0.1:8080".into());
    let dir =
        PathBuf::from(env::var("CHLOVOID_HOME").unwrap_or_else(|_| ".chlovoid/desktop".into()))
            .join(files::digest(url.as_bytes()));
    fs::create_dir_all(&dir)?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&dir, fs::Permissions::from_mode(0o700))?;
    }
    let core = Core::open(
        dir.join("cache.sqlite").to_string_lossy().into(),
        url,
        env::var("CHLOVOID_TOKEN")?,
    )?;
    iced::daemon(
        |_: &Desk, _| String::from("ChloVoid"),
        Desk::update,
        Desk::view,
    )
    .subscription(Desk::subscriptions)
    .theme(|_, _| Theme::Light)
    .run_with(move || Desk::init(core, dir))?;
    Ok(())
}

#[derive(Debug, Clone)]
enum Msg {
    Tick,
    Sync,
    Done(Result<String, String>),
    Edit(text_editor::Action),
    Meta(&'static str, String),
    Open(String),
    CloseTab,
    New,
    Name(String),
    Save,
    Query(String),
    Palette,
    Quick,
    Body(String),
    Send,
    Close(window::Id),
    Drop(PathBuf),
    Import,
    Cancel,
    Zen,
    Vim,
    Normal(bool),
    Diff,
    Page(usize),
    Quit,
    Ignore,
    Toggle(String),
}

struct Desk {
    core: Arc<Core>,
    dir: PathBuf,
    main: window::Id,
    quick: Option<window::Id>,
    #[cfg(any(target_os = "macos", target_os = "windows"))]
    native: Option<native::Native>,
    paths: Vec<String>,
    local: Vec<PathBuf>,
    mount: Option<PathBuf>,
    tabs: Vec<String>,
    collapsed: Vec<String>,
    path: String,
    base: String,
    content: text_editor::Content,
    preview: Vec<markdown::Item>,
    pages: Vec<std::ops::Range<usize>>,
    preview_page: usize,
    metadata: Option<serde_yaml::Value>,
    query: String,
    palette: bool,
    memo: String,
    memos: Vec<String>,
    status: String,
    dirty: bool,
    refresh: Option<Instant>,
    last: Instant,
    syncing: bool,
    zen: bool,
    vim: bool,
    normal: bool,
    diff: Option<String>,
    drop: Option<PathBuf>,
}
type Work = Result<Task<Msg>, String>;
fn err(e: impl std::fmt::Display) -> String {
    e.to_string()
}
fn settings(quick: bool) -> window::Settings {
    window::Settings {
        size: if quick {
            iced::Size::new(480., 168.)
        } else {
            iced::Size::new(1250., 800.)
        },
        position: window::Position::Centered,
        level: if quick {
            window::Level::AlwaysOnTop
        } else {
            window::Level::Normal
        },
        exit_on_close_request: false,
        ..Default::default()
    }
}

impl Desk {
    fn init(core: Arc<Core>, dir: PathBuf) -> (Self, Task<Msg>) {
        let (main, start) = window::open(settings(false));
        let mount = env::var_os("CHLOVOID_MOUNT").and_then(|p| fs::canonicalize(p).ok());
        let local = mount
            .as_ref()
            .and_then(|p| files::collect(p).ok())
            .unwrap_or_default();
        let memo = fs::read_to_string(dir.join("memo.txt")).unwrap_or_default();
        let mut app = Self {
            core,
            dir,
            main,
            quick: None,
            #[cfg(any(target_os = "macos", target_os = "windows"))]
            native: None,
            paths: vec![],
            local,
            mount,
            tabs: vec![],
            collapsed: vec![],
            path: String::new(),
            base: String::new(),
            content: text_editor::Content::new(),
            preview: vec![],
            pages: vec![],
            preview_page: 0,
            metadata: None,
            query: String::new(),
            palette: false,
            memo,
            memos: vec![],
            status: String::new(),
            dirty: false,
            refresh: None,
            last: Instant::now(),
            syncing: false,
            zen: false,
            vim: false,
            normal: false,
            diff: None,
            drop: None,
        };
        app.reload();
        (app, start.map(|_| Msg::Sync))
    }
    fn reload(&mut self) {
        if let Ok(notes) = self.core.notes() {
            self.paths = notes.into_iter().map(|n| n.path).collect();
        }
        if let Ok(m) = self.core.memos(None, None, 15) {
            self.memos = m.into_iter().map(|n| n.body).collect();
        }
    }
    fn subscriptions(&self) -> Subscription<Msg> {
        Subscription::batch([
            iced::time::every(Duration::from_millis(125)).map(|_| Msg::Tick),
            window::close_requests().map(Msg::Close),
            iced::event::listen_with(|event, _, _| match event {
                iced::Event::Window(window::Event::FileDropped(p)) => Some(Msg::Drop(p)),
                iced::Event::Keyboard(iced::keyboard::Event::KeyPressed {
                    key, modifiers, ..
                }) if modifiers.command() => match key.as_ref() {
                    Key::Character("k") => Some(Msg::Palette),
                    Key::Character("s") => Some(Msg::Save),
                    Key::Character("n") => Some(Msg::New),
                    Key::Character("m") => Some(Msg::Quick),
                    Key::Character("w") => Some(Msg::CloseTab),
                    _ => None,
                },
                _ => None,
            }),
        ])
    }
    fn draft(&self) -> PathBuf {
        self.dir.join(files::digest(self.path.as_bytes()) + ".json")
    }
    fn persist(&mut self) -> Result<(), String> {
        if self.dirty {
            let body = self.content.text();
            let data = serde_json::to_vec(&(&self.path, &self.base, &body)).map_err(err)?;
            files::write_atomic(&self.draft(), &data).map_err(err)?;
            self.render(&body);
        }
        self.refresh = None;
        Ok(())
    }
    fn render(&mut self, body: &str) {
        let parsed = files::frontmatter(body);
        let source = parsed.as_ref().map(|(_, v)| *v).unwrap_or(body);
        self.metadata = parsed.map(|(fields, _)| fields);
        self.pages = files::pages(source);
        self.preview_page = self.preview_page.min(self.pages.len() - 1);
        self.preview = markdown::parse(&source[self.pages[self.preview_page].clone()]).collect();
    }
    fn open(&mut self, path: String) -> Result<(), String> {
        self.persist()?;
        let draft = self.dir.join(files::digest(path.as_bytes()) + ".json");
        let (base, body, dirty) = if draft.exists() {
            let (_, b, s): (String, String, String) =
                serde_json::from_slice(&fs::read(draft).map_err(err)?).map_err(err)?;
            (b, s, true)
        } else if let Some(p) = self.local.iter().find(|p| p.to_string_lossy() == path) {
            let s = fs::read_to_string(p).map_err(err)?;
            (files::digest(s.as_bytes()), s, false)
        } else if let Some(n) = self.core.note(path.clone()).map_err(err)? {
            (n.sha256, n.content, false)
        } else if path.starts_with("blog/") {
            let title = path.rsplit('/').next().unwrap().trim_end_matches(".md");
            (
                String::new(),
                format!(
                    "---\ntitle: {title:?}\ndate: {}\ntags: []\ndraft: true\n---\n",
                    chrono::Local::now().date_naive()
                ),
                true,
            )
        } else {
            (String::new(), String::new(), true)
        };
        if !self.tabs.contains(&path) {
            self.tabs.push(path.clone())
        }
        self.path = path;
        self.base = base;
        self.content = text_editor::Content::with_text(&body);
        self.preview_page = 0;
        self.render(&body);
        self.palette = false;
        self.dirty = dirty;
        self.diff = None;
        Ok(())
    }
    fn update(&mut self, msg: Msg) -> Task<Msg> {
        self.handle(msg).unwrap_or_else(|e| {
            self.status = e;
            Task::none()
        })
    }
    fn handle(&mut self, msg: Msg) -> Work {
        match msg {
            Msg::Tick => {
                if self
                    .refresh
                    .is_some_and(|i| i.elapsed() > Duration::from_millis(300))
                {
                    self.persist()?;
                }
                #[cfg(any(target_os = "macos", target_os = "windows"))]
                if let Some(open) = self.native.as_ref().and_then(|n| n.poll()) {
                    if open {
                        return self.handle(Msg::Quick);
                    }
                    return Ok(Task::batch([
                        window::change_mode(self.main, window::Mode::Windowed),
                        window::gain_focus(self.main),
                    ]));
                }
                if !self.syncing && self.last.elapsed().as_secs() > 40 {
                    return self.handle(Msg::Sync);
                }
            }
            Msg::Sync if !self.syncing => {
                #[cfg(any(target_os = "macos", target_os = "windows"))]
                if self.native.is_none() {
                    self.native = native::Native::new()
                        .map_err(|e| eprintln!("托盘或快捷键不可用 {e}"))
                        .ok()
                }
                self.syncing = true;
                let core = self.core.clone();
                return Ok(Task::perform(
                    async move {
                        tokio::task::spawn_blocking(move || {
                            core.sync_now()
                                .map(|s| {
                                    format!(
                                        "已同步 · {} 待发送 · {} 冲突或异常",
                                        s.pending, s.issues
                                    )
                                })
                                .map_err(err)
                        })
                        .await
                        .map_err(err)?
                    },
                    Msg::Done,
                ));
            }
            Msg::Done(r) => {
                self.last = Instant::now();
                self.syncing = false;
                self.status = r.unwrap_or_else(|e| format!("离线 · {e}"));
                self.reload();
                if !self.dirty
                    && self.paths.contains(&self.path)
                    && self
                        .core
                        .note(self.path.clone())
                        .map_err(err)?
                        .is_some_and(|n| n.sha256 != self.base)
                {
                    self.open(self.path.clone())?
                }
            }
            Msg::Quick => {
                if let Some(id) = self.quick {
                    return Ok(window::gain_focus(id));
                }
                let (id, open) = window::open(settings(true));
                self.quick = Some(id);
                return Ok(open.then(|_| text_input::focus("memo")));
            }
            Msg::Body(s) => {
                self.memo = s;
                files::write_atomic(&self.dir.join("memo.txt"), self.memo.as_bytes())
                    .map_err(err)?;
            }
            Msg::Send if !self.memo.trim().is_empty() => {
                self.core.append_memo(self.memo.clone()).map_err(err)?;
                self.memo.clear();
                let _ = fs::remove_file(self.dir.join("memo.txt"));
                self.reload();
                let close = self
                    .quick
                    .take()
                    .map(window::close)
                    .unwrap_or_else(Task::none);
                return Ok(Task::batch([close, self.handle(Msg::Sync)?]));
            }
            Msg::Close(id) if id == self.main => {
                self.persist()?;
                #[cfg(any(target_os = "macos", target_os = "windows"))]
                if self.native.is_some() {
                    return Ok(window::change_mode(id, window::Mode::Hidden));
                }
                return Ok(iced::exit());
            }
            Msg::Close(id) => {
                self.quick = None;
                return Ok(window::close(id));
            }
            Msg::Quit => {
                self.persist()?;
                return Ok(iced::exit());
            }
            Msg::Open(p) => self.open(p)?,
            Msg::CloseTab => {
                self.persist()?;
                self.tabs.retain(|p| p != &self.path);
                if let Some(p) = self.tabs.last() {
                    self.open(p.clone())?
                } else {
                    self.path.clear();
                    self.dirty = false;
                }
            }
            Msg::Palette | Msg::New => {
                self.palette = true;
                self.query = if matches!(msg, Msg::New) {
                    "projects/".into()
                } else {
                    String::new()
                };
                return Ok(text_input::focus("query"));
            }
            Msg::Query(q) => self.query = q,
            Msg::Name(p) => {
                let mut p = p.trim().to_owned();
                if !p.ends_with(".md") {
                    p += ".md"
                }
                self.open(p)?
            }
            Msg::Edit(a) => {
                if a.is_edit() {
                    self.dirty = true;
                    self.refresh = Some(Instant::now());
                    self.diff = None;
                }
                self.content.perform(a)
            }
            Msg::Page(page) => {
                self.preview_page = page;
                self.render(&self.content.text());
            }
            Msg::Meta(k, v) => {
                let body = files::change(&self.content.text(), k, &v).ok_or("YAML 格式无效")?;
                self.metadata = files::frontmatter(&body).map(|(m, _)| m);
                if k == "tags" {
                    if let Some(m) = &mut self.metadata {
                        m["tags"] = serde_yaml::Value::String(v)
                    }
                }
                self.content = text_editor::Content::with_text(&body);
                self.dirty = true;
                self.refresh = Some(Instant::now());
            }
            Msg::Save if self.dirty => {
                self.persist()?;
                let body = self.content.text();
                if let Some(p) = self.local.iter().find(|p| p.to_string_lossy() == self.path) {
                    files::write_local(p, &self.base, &body).map_err(err)?;
                    self.base = files::digest(body.as_bytes());
                } else {
                    self.base = self
                        .core
                        .save_note(self.path.clone(), body, self.base.clone())
                        .map_err(err)?
                        .sha256;
                }
                self.dirty = false;
                self.reload();
                fs::remove_file(self.draft()).map_err(err)?;
                return self.handle(Msg::Sync);
            }
            Msg::Drop(path) => self.drop = Some(path),
            Msg::Import => {
                let root = self.drop.take().ok_or("请先拖入目录")?;
                let parent = root.parent().ok_or("不能导入根目录")?;
                let mut count = 0;
                for p in files::collect(&root).map_err(err)? {
                    let name = format!(
                        "projects/{}",
                        p.strip_prefix(parent)
                            .map_err(err)?
                            .to_string_lossy()
                            .replace('\\', "/")
                    );
                    if self.core.note(name.clone()).map_err(err)?.is_none() {
                        self.core
                            .save_note(name, fs::read_to_string(p).map_err(err)?, String::new())
                            .map_err(err)?;
                        count += 1;
                    }
                }
                self.reload();
                self.status = format!("已导入 {count} 篇，重名已跳过")
            }
            Msg::Cancel => {
                self.drop = None;
                self.palette = false;
                self.diff = None
            }
            Msg::Diff => {
                self.diff = Some(files::diff(
                    self.local
                        .iter()
                        .find(|p| p.to_string_lossy() == self.path)
                        .ok_or("请打开挂载文件")?,
                )?)
            }
            Msg::Zen => self.zen = !self.zen,
            Msg::Vim => {
                self.vim = !self.vim;
                self.normal = self.vim
            }
            Msg::Normal(n) => self.normal = n,
            Msg::Toggle(p) => {
                if self.collapsed.contains(&p) {
                    self.collapsed.retain(|x| x != &p)
                } else {
                    self.collapsed.push(p)
                }
            }
            _ => {}
        }
        Ok(Task::none())
    }
    fn view(&self, id: window::Id) -> Element<'_, Msg> {
        if id != self.main {
            return container(
                column![
                    text("快速记录").size(20),
                    row![
                        text_input("此刻在想什么？", &self.memo)
                            .id("memo")
                            .on_input(Msg::Body)
                            .on_submit(Msg::Send)
                            .padding(10),
                        button("记录").on_press(Msg::Send)
                    ]
                    .spacing(10),
                    text(&self.status).size(12)
                ]
                .spacing(14),
            )
            .padding(22)
            .into();
        }
        let mut top = row![
            text("ChloVoid").size(22),
            button("专注").on_press(Msg::Zen),
            button("保存").on_press(Msg::Save)
        ]
        .spacing(10)
        .align_y(iced::Center);
        if !self.zen {
            top = top
                .push(button("新建").on_press(Msg::New))
                .push(button("命令  ⌘ K").on_press(Msg::Palette))
                .push(button("树洞").on_press(Msg::Quick))
                .push(button(if self.syncing { "同步中" } else { "同步" }).on_press(Msg::Sync))
                .push(
                    button(if self.vim {
                        if self.normal { "NORMAL" } else { "INSERT" }
                    } else {
                        "Vim"
                    })
                    .on_press(Msg::Vim),
                )
                .push(button("退出").on_press(Msg::Quit))
        }
        let mut page = column![top].spacing(12);
        if let Some(root) = &self.drop {
            page = page.push(
                row![
                    text(format!("将 {} 中的 Markdown 导入并同步？", root.display())),
                    button("确认导入").on_press(Msg::Import),
                    button("取消").on_press(Msg::Cancel)
                ]
                .spacing(10),
            )
        }
        if self.palette {
            let mut list = column![
                row![
                    text_input("输入文件名搜索，或输入完整路径新建", &self.query)
                        .id("query")
                        .on_input(Msg::Query)
                        .on_submit(Msg::Name(self.query.clone()))
                        .padding(10),
                    button("关闭").on_press(Msg::Cancel)
                ]
                .spacing(10)
            ]
            .spacing(5);
            for (label, msg) in [
                ("新建", Msg::New),
                ("树洞", Msg::Quick),
                ("保存", Msg::Save),
                ("专注", Msg::Zen),
                ("同步", Msg::Sync),
            ] {
                if label.contains(&self.query) {
                    list = list.push(button(label).style(button::text).on_press(msg))
                }
            }
            for path in self
                .paths
                .iter()
                .filter(|p| p.to_lowercase().contains(&self.query.to_lowercase()))
                .take(8)
            {
                list = list.push(
                    button(text(path))
                        .style(button::text)
                        .on_press(Msg::Open(path.clone())),
                )
            }
            page = page.push(scrollable(list).height(200))
        }
        let mut main = row![].spacing(16).height(Fill);
        if !self.zen {
            let mut tree = column![text("工作区").size(18)].spacing(4);
            let mut folders = std::collections::BTreeSet::new();
            for path in &self.paths {
                let parts: Vec<_> = path.split('/').collect();
                let mut hidden = false;
                for i in 1..parts.len() {
                    let key = parts[..i].join("/");
                    hidden = self.collapsed.contains(&key);
                    if folders.insert(key.clone()) {
                        tree = tree.push(
                            button(text(format!(
                                "{}{}  {}",
                                "  ".repeat(i - 1),
                                if hidden { "▸" } else { "▾" },
                                parts[i - 1]
                            )))
                            .style(button::text)
                            .on_press(Msg::Toggle(key)),
                        );
                    }
                    if hidden {
                        break;
                    }
                }
                if !hidden {
                    tree = tree.push(
                        button(text(format!(
                            "{}{}",
                            "  ".repeat(parts.len() - 1),
                            parts.last().unwrap()
                        )))
                        .width(Fill)
                        .style(if *path == self.path {
                            button::primary
                        } else {
                            button::text
                        })
                        .on_press(Msg::Open(path.clone())),
                    );
                }
            }
            if let Some(root) = &self.mount {
                tree = tree.push(text("本机目录 · 不同步"));
                for path in &self.local {
                    tree = tree.push(
                        button(text(
                            path.strip_prefix(root)
                                .unwrap_or(path)
                                .display()
                                .to_string(),
                        ))
                        .style(button::text)
                        .on_press(Msg::Open(path.display().to_string())),
                    )
                }
            }
            main = main.push(scrollable(tree).width(215))
        }
        if self.path.is_empty() {
            let mut timeline = column![
                text("最近的树洞").size(26),
                text("选择左侧文档，或拖入 Markdown 目录")
            ]
            .spacing(18);
            for m in &self.memos {
                timeline = timeline.push(
                    container(text(m))
                        .style(container::rounded_box)
                        .padding(14)
                        .width(Fill),
                )
            }
            main = main.push(scrollable(timeline).width(Fill))
        } else {
            let mut area = column![].spacing(8).width(Fill);
            if !self.zen {
                let mut tabs = row![].spacing(5);
                for path in &self.tabs {
                    tabs = tabs.push(
                        button(text(path.rsplit('/').next().unwrap()))
                            .style(if *path == self.path {
                                button::primary
                            } else {
                                button::secondary
                            })
                            .on_press(Msg::Open(path.clone())),
                    )
                }
                area = area.push(row![
                    scrollable(tabs)
                        .direction(iced::widget::scrollable::Direction::Horizontal(
                            Default::default()
                        ))
                        .width(Fill),
                    button("×").on_press(Msg::CloseTab)
                ]);
                if self.local.iter().any(|p| p.to_string_lossy() == self.path) {
                    area = area.push(button("Git · 对比 HEAD~1").on_press(Msg::Diff))
                }
                if self.path.starts_with("blog/")
                    && let Some(meta) = &self.metadata
                {
                    let tags = meta["tags"]
                        .as_sequence()
                        .into_iter()
                        .flatten()
                        .filter_map(|v| v.as_str())
                        .collect::<Vec<_>>()
                        .join(", ");
                    area = area.push(
                        row![
                            text_input("标题", meta["title"].as_str().unwrap_or(""))
                                .on_input(|s| Msg::Meta("title", s)),
                            text_input("日期", meta["date"].as_str().unwrap_or(""))
                                .on_input(|s| Msg::Meta("date", s)),
                            text_input("标签", meta["tags"].as_str().unwrap_or(&tags))
                                .on_input(|s| Msg::Meta("tags", s)),
                            checkbox("草稿", meta["draft"].as_bool().unwrap_or(false))
                                .on_toggle(|v| Msg::Meta("draft", v.to_string()))
                        ]
                        .spacing(8),
                    )
                }
            }
            if !self.zen && self.pages.len() > 1 {
                let page = self.preview_page;
                area = area.push(
                    row![
                        text(format!("分段预览  {} / {}", page + 1, self.pages.len())),
                        button("上一段").on_press_maybe(page.checked_sub(1).map(Msg::Page)),
                        button("下一段").on_press_maybe(
                            (page + 1 < self.pages.len()).then_some(Msg::Page(page + 1))
                        )
                    ]
                    .spacing(10)
                    .align_y(iced::Center),
                );
            }
            let editor = text_editor(&self.content)
                .padding(14)
                .height(Fill)
                .on_action(Msg::Edit)
                .key_binding(|e| {
                    if self.vim && e.status == text_editor::Status::Focused {
                        if e.key == Key::Named(Named::Escape) {
                            return Some(Binding::Custom(Msg::Normal(true)));
                        }
                        if self.normal && !e.modifiers.command() {
                            return match e.key.as_ref() {
                                Key::Character("i") => Some(Binding::Custom(Msg::Normal(false))),
                                Key::Character("h") => Some(Binding::Move(Motion::Left)),
                                Key::Character("j") => Some(Binding::Move(Motion::Down)),
                                Key::Character("k") => Some(Binding::Move(Motion::Up)),
                                Key::Character("l") => Some(Binding::Move(Motion::Right)),
                                Key::Character("w") => Some(Binding::Move(Motion::WordRight)),
                                Key::Character("b") => Some(Binding::Move(Motion::WordLeft)),
                                Key::Character("x") => Some(Binding::Delete),
                                _ => None,
                            };
                        }
                    }
                    Binding::from_key_press(e)
                });
            let mut split = row![container(editor).width(Fill)].spacing(14);
            if !self.zen {
                if let Some(diff) = &self.diff {
                    split = split.push(
                        column![
                            button("关闭对比").on_press(Msg::Cancel),
                            scrollable(text(diff).font(iced::Font::MONOSPACE))
                        ]
                        .width(Fill),
                    )
                } else {
                    split = split.push(
                        scrollable(
                            markdown::view(
                                &self.preview,
                                markdown::Settings::default(),
                                markdown::Style::from_palette(Theme::Light.palette()),
                            )
                            .map(|_| Msg::Ignore),
                        )
                        .width(Fill),
                    )
                }
            }
            main = main.push(area.push(split));
        }
        container(
            page.push(main).push(
                text(format!(
                    "{}  {}   {}",
                    if self.dirty { "●" } else { "" },
                    self.path,
                    self.status
                ))
                .size(13),
            ),
        )
        .padding(18)
        .into()
    }
}
