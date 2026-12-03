//! Which keystrokes copy and paste safely in the app the user is working in.
//!
//! Ctrl+C means "stop the running command" in a terminal when nothing is
//! selected, so terminals (and editors with a built-in terminal) get
//! Ctrl+Insert, the classic copy shortcut that never interrupts anything.

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum AppKind {
    /// Ctrl+C / Ctrl+V.
    Normal,
    /// An editor or IDE with a built-in terminal: copy with Ctrl+Insert.
    Ide,
    /// A terminal: copy with Ctrl+Insert, paste with Shift+Insert, and never
    /// paste a line break automatically (it would run a command).
    Terminal,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Keys {
    CtrlC,
    CtrlInsert,
    CtrlV,
    ShiftInsert,
}

const TERMINAL_CLASSES: &[&str] = &[
    "ConsoleWindowClass",            // classic console (cmd, PowerShell)
    "CASCADIA_HOSTING_WINDOW_CLASS", // Windows Terminal
    "mintty",                        // Git Bash, Cygwin, MSYS2
    "PuTTY",
    "KiTTY",
    "VirtualConsoleClass", // ConEmu, Cmder
    "TMobaXtermForm",
];

const TERMINAL_EXES: &[&str] = &[
    "windowsterminal.exe",
    "openconsole.exe",
    "conhost.exe",
    "cmd.exe",
    "powershell.exe",
    "pwsh.exe",
    "wezterm-gui.exe",
    "alacritty.exe",
    "tabby.exe",
    "hyper.exe",
    "mintty.exe",
    "putty.exe",
    "kitty.exe",
    "conemu.exe",
    "conemu64.exe",
    "mobaxterm.exe",
    "windterm.exe",
    "termius.exe",
    "warp.exe",
    "ghostty.exe",
];

const IDE_EXES: &[&str] = &[
    "code.exe",
    "code - insiders.exe",
    "cursor.exe",
    "windsurf.exe",
    "zed.exe",
    "devenv.exe",
    "idea64.exe",
    "pycharm64.exe",
    "webstorm64.exe",
    "goland64.exe",
    "clion64.exe",
    "rider64.exe",
    "rustrover64.exe",
    "phpstorm64.exe",
    "rubymine64.exe",
    "datagrip64.exe",
    "studio64.exe",
];

/// Classifies a window by its class name and its process's exe (file name or full path).
pub fn classify(window_class: &str, exe: &str) -> AppKind {
    let exe = exe.rsplit(['\\', '/']).next().unwrap_or(exe).to_ascii_lowercase();
    if TERMINAL_CLASSES.iter().any(|c| c.eq_ignore_ascii_case(window_class)) || TERMINAL_EXES.contains(&exe.as_str()) {
        AppKind::Terminal
    } else if IDE_EXES.contains(&exe.as_str()) {
        AppKind::Ide
    } else {
        AppKind::Normal
    }
}

impl AppKind {
    pub fn copy_keys(self) -> Keys {
        match self {
            AppKind::Normal => Keys::CtrlC,
            AppKind::Ide | AppKind::Terminal => Keys::CtrlInsert,
        }
    }

    pub fn paste_keys(self) -> Keys {
        match self {
            AppKind::Terminal => Keys::ShiftInsert,
            AppKind::Normal | AppKind::Ide => Keys::CtrlV,
        }
    }

    /// Whether `text` may be pasted automatically. In a terminal, a line break
    /// would run whatever came before it.
    pub fn may_auto_paste(self, text: &str) -> bool {
        self != AppKind::Terminal || !text.contains(['\n', '\r'])
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn classifies_by_class_or_exe() {
        assert_eq!(classify("CASCADIA_HOSTING_WINDOW_CLASS", "WindowsTerminal.exe"), AppKind::Terminal);
        assert_eq!(classify("ConsoleWindowClass", ""), AppKind::Terminal);
        assert_eq!(classify("mintty", r"C:\Program Files\Git\usr\bin\mintty.exe"), AppKind::Terminal);
        assert_eq!(classify("Chrome_WidgetWin_1", r"C:\Users\a\AppData\Local\Programs\Microsoft VS Code\Code.exe"), AppKind::Ide);
        assert_eq!(classify("SunAwtFrame", "idea64.exe"), AppKind::Ide);
        assert_eq!(classify("Chrome_WidgetWin_1", r"C:\Program Files\Google\Chrome\Application\chrome.exe"), AppKind::Normal);
        assert_eq!(classify("Notepad", "notepad.exe"), AppKind::Normal);
    }

    #[test]
    fn keys_never_interrupt_terminals() {
        assert_eq!(AppKind::Normal.copy_keys(), Keys::CtrlC);
        assert_eq!(AppKind::Ide.copy_keys(), Keys::CtrlInsert);
        assert_eq!(AppKind::Terminal.copy_keys(), Keys::CtrlInsert);
        assert_eq!(AppKind::Normal.paste_keys(), Keys::CtrlV);
        assert_eq!(AppKind::Ide.paste_keys(), Keys::CtrlV);
        assert_eq!(AppKind::Terminal.paste_keys(), Keys::ShiftInsert);
    }

    #[test]
    fn no_auto_paste_of_line_breaks_into_terminals() {
        assert!(AppKind::Terminal.may_auto_paste("git status"));
        assert!(!AppKind::Terminal.may_auto_paste("git status\n"));
        assert!(!AppKind::Terminal.may_auto_paste("a\r\nb"));
        assert!(AppKind::Ide.may_auto_paste("fn main() {\n}\n"));
        assert!(AppKind::Normal.may_auto_paste("a\nb"));
    }
}
