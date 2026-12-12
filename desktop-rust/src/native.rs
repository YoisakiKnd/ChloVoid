use global_hotkey::{GlobalHotKeyEvent, GlobalHotKeyManager, HotKeyState};
use tray_icon::{Icon, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent};

pub struct Native {
    _manager: GlobalHotKeyManager,
    _tray: TrayIcon,
}
impl Native {
    pub fn new() -> Result<Self, Box<dyn std::error::Error>> {
        let manager = GlobalHotKeyManager::new()?;
        let key = std::env::var("CHLOVOID_HOTKEY").unwrap_or_else(|_| "Alt+Space".into());
        manager.register(key.parse()?)?;
        let mut rgba = Vec::new();
        for y in -16i32..16 {
            for x in -16i32..16 {
                let r = x * x + y * y;
                rgba.extend(if (70..210).contains(&r) && (x < 0 || y.abs() > 4) {
                    [37, 156, 119, 255]
                } else {
                    [0, 0, 0, 0]
                });
            }
        }
        let tray = TrayIconBuilder::new()
            .with_tooltip("ChloVoid · 树洞")
            .with_icon(Icon::from_rgba(rgba, 32, 32)?)
            .build()?;
        Ok(Self {
            _manager: manager,
            _tray: tray,
        })
    }
    pub fn poll(&self) -> Option<bool> {
        if GlobalHotKeyEvent::receiver()
            .try_iter()
            .any(|e| e.state == HotKeyState::Pressed)
        {
            return Some(true);
        }
        if TrayIconEvent::receiver().try_iter().any(|e| {
            matches!(
                e,
                TrayIconEvent::Click {
                    button_state: MouseButtonState::Up,
                    ..
                }
            )
        }) {
            return Some(false);
        }
        None
    }
}
