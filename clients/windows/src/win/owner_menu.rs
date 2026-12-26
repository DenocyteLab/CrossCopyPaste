//! The tray menu as Windows' own popup menu, with rows it draws itself
//! (MFT_OWNERDRAW): 36 px tall at 100%, for touch, with a mark only where it
//! says something (crate::menu). Windows keeps the menu: the keyboard, Esc,
//! closing when you click away, its frame and rounded corners. The rows are
//! sized and drawn on WM_MEASUREITEM and WM_DRAWITEM, sent to the tray
//! window while the menu is open, for the screen it opens on.

use super::util::wide;
use crate::menu::{Entry, Metrics, Palette};
use std::cell::RefCell;
use std::{mem, ptr};
use windows_sys::Win32::Foundation::{COLORREF, HWND, POINT, RECT, SIZE};
use windows_sys::Win32::Graphics::Gdi::{
    BI_RGB, BITMAPINFO, BITMAPINFOHEADER, COLOR_GRAYTEXT, COLOR_HIGHLIGHT, COLOR_HIGHLIGHTTEXT, COLOR_MENU, COLOR_MENUTEXT, CreateFontIndirectW,
    CreateSolidBrush, DIB_RGB_COLORS, DT_NOPREFIX, DT_RIGHT, DT_SINGLELINE, DT_VCENTER, DeleteObject, DrawTextW, FW_NORMAL, FW_SEMIBOLD, GetDC, GetSysColor,
    GetTextExtentPoint32W, HDC, HFONT, LOGFONTW, MONITOR_DEFAULTTONEAREST, MonitorFromPoint, ReleaseDC, SYS_COLOR_INDEX, SelectObject, SetBkMode,
    SetDIBitsToDevice, SetTextColor, TRANSPARENT,
};
use windows_sys::Win32::UI::Controls::{DRAWITEMSTRUCT, MEASUREITEMSTRUCT, ODS_SELECTED, ODT_MENU};
use windows_sys::Win32::UI::HiDpi::{GetDpiForMonitor, MDT_EFFECTIVE_DPI, SystemParametersInfoForDpi};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    CreatePopupMenu, DestroyMenu, GetCursorPos, InsertMenuItemW, MENUINFO, MENUITEMINFOW, MFS_CHECKED, MFS_DEFAULT, MFS_GRAYED, MFT_OWNERDRAW, MFT_SEPARATOR,
    MIIM_DATA, MIIM_FTYPE, MIIM_ID, MIIM_STATE, MIM_BACKGROUND, MIM_STYLE, MNS_NOCHECK, NONCLIENTMETRICSW, PostMessageW, SPI_GETHIGHCONTRAST,
    SPI_GETNONCLIENTMETRICS, SetForegroundWindow, SetMenuInfo, SystemParametersInfoW, TPM_BOTTOMALIGN, TPM_NONOTIFY, TPM_RETURNCMD, TPM_RIGHTBUTTON,
    TrackPopupMenu, WM_NULL,
};

/// The menu while it's open: what its rows are drawn from.
struct Open {
    entries: Vec<Entry>,
    palette: Palette,
    metrics: Metrics,
    /// The words, the update's words (bold), and the shortcuts.
    fonts: [HFONT; 3],
}

thread_local! {
    static OPEN: RefCell<Option<Open>> = const { RefCell::new(None) };
}

/// What each row's dwItemData points to: its name for screen readers, as
/// MSAAMENUINFO (which must come first), then where it is in the menu.
#[repr(C)]
struct RowData {
    signature: u32,
    chars: u32,
    text: *mut u16,
    index: usize,
}

/// MSAAMENUINFO's signature (oleacc.h): the item names itself.
const MSAA_MENU_SIG: u32 = 0xAA0D_F00D;

/// HIGHCONTRASTW (winuser.h), and its flag for High Contrast being on.
#[repr(C)]
struct HighContrast {
    size: u32,
    flags: u32,
    scheme: *mut u16,
}
const HCF_HIGHCONTRASTON: u32 = 1;

/// Shows the menu at the pointer, its rows drawn for light or dark mode
/// (`dark`), or in High Contrast's colours while it's on, and returns the
/// command chosen (0 for none). `command` gives each item's.
pub fn track(hwnd: HWND, entries: Vec<Entry>, dark: bool, command: impl Fn(&crate::menu::Item) -> usize) -> usize {
    unsafe {
        let mut pt = POINT { x: 0, y: 0 };
        GetCursorPos(&mut pt);
        // The scale of the screen it opens on.
        let (mut dpi, mut dpi_y) = (96u32, 96u32);
        GetDpiForMonitor(MonitorFromPoint(pt, MONITOR_DEFAULTTONEAREST), MDT_EFFECTIVE_DPI, &mut dpi, &mut dpi_y);
        let menu_font = menu_font(dpi);
        // Its size, which Accessibility › Text size enlarges.
        let metrics = Metrics::at(dpi, menu_font.lfHeight.abs());
        let palette = palette(dark);
        let fonts = fonts(&menu_font, &metrics);
        let back = CreateSolidBrush(colorref(palette.back));

        let popup = CreatePopupMenu();
        // No room for Windows' own tick (the rows draw theirs), and the
        // menu's background around the rows the same as theirs.
        let style =
            MENUINFO { cbSize: mem::size_of::<MENUINFO>() as u32, fMask: MIM_STYLE | MIM_BACKGROUND, dwStyle: MNS_NOCHECK, hbrBack: back, ..mem::zeroed() };
        SetMenuInfo(popup, &style);
        // Kept until the menu is gone: the rows point at them.
        let mut texts: Vec<Vec<u16>> = entries
            .iter()
            .map(|e| match e {
                Entry::Item(item) => wide(&item.text),
                Entry::Separator => vec![0],
            })
            .collect();
        let mut rows: Vec<RowData> = texts
            .iter_mut()
            .zip(&entries)
            .enumerate()
            .map(|(index, (text, entry))| match entry {
                Entry::Item(_) => RowData { signature: MSAA_MENU_SIG, chars: (text.len() - 1) as u32, text: text.as_mut_ptr(), index },
                Entry::Separator => RowData { signature: 0, chars: 0, text: ptr::null_mut(), index },
            })
            .collect();
        for (position, (entry, row)) in entries.iter().zip(rows.iter_mut()).enumerate() {
            let mut info: MENUITEMINFOW = mem::zeroed();
            info.cbSize = mem::size_of::<MENUITEMINFOW>() as u32;
            info.fMask = MIIM_FTYPE | MIIM_DATA;
            info.fType = MFT_OWNERDRAW;
            info.dwItemData = row as *mut RowData as usize;
            match entry {
                Entry::Separator => info.fType |= MFT_SEPARATOR,
                Entry::Item(item) => {
                    info.fMask |= MIIM_ID | MIIM_STATE;
                    info.wID = command(item) as u32;
                    // For screen readers too: greyed out, ticked, the one that stands out.
                    for (on, state) in [(item.greyed, MFS_GRAYED), (item.mark == crate::menu::Mark::Tick, MFS_CHECKED), (item.bold, MFS_DEFAULT)] {
                        if on {
                            info.fState |= state;
                        }
                    }
                }
            }
            InsertMenuItemW(popup, position as u32, 1, &info);
        }

        OPEN.with(|open| *open.borrow_mut() = Some(Open { entries, palette, metrics, fonts }));
        SetForegroundWindow(hwnd);
        let cmd = TrackPopupMenu(popup, TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON | TPM_BOTTOMALIGN, pt.x, pt.y, 0, hwnd, ptr::null());
        PostMessageW(hwnd, WM_NULL, 0, 0);
        DestroyMenu(popup);
        OPEN.with(|open| open.borrow_mut().take());
        for font in fonts {
            DeleteObject(font);
        }
        DeleteObject(back);
        drop((rows, texts));
        cmd.max(0) as usize
    }
}

/// Windows' menu font (NONCLIENTMETRICS' lfMenuFont) for the screen's
/// scale, with the Text size chosen in Settings; Segoe UI, 9 pt, if it can't
/// be had.
fn menu_font(dpi: u32) -> LOGFONTW {
    unsafe {
        let mut metrics: NONCLIENTMETRICSW = mem::zeroed();
        metrics.cbSize = mem::size_of::<NONCLIENTMETRICSW>() as u32;
        if SystemParametersInfoForDpi(SPI_GETNONCLIENTMETRICS, metrics.cbSize, (&mut metrics as *mut NONCLIENTMETRICSW).cast(), 0, dpi) != 0
            && metrics.lfMenuFont.lfHeight != 0
        {
            return metrics.lfMenuFont;
        }
        let mut font: LOGFONTW = mem::zeroed();
        font.lfHeight = -((12 * dpi as i32 + 48) / 96);
        for (to, from) in font.lfFaceName.iter_mut().zip(wide("Segoe UI")) {
            *to = from;
        }
        font
    }
}

/// The menu's font at the rows' sizes (crate::menu::Metrics): the words, the
/// update's in bold, and the shortcuts.
fn fonts(base: &LOGFONTW, m: &Metrics) -> [HFONT; 3] {
    let font = |px: i32, weight: u32| {
        let mut f = *base;
        f.lfHeight = -px;
        f.lfWidth = 0;
        f.lfWeight = weight as i32;
        unsafe { CreateFontIndirectW(&f) }
    };
    [font(m.text, FW_NORMAL), font(m.text, FW_SEMIBOLD), font(m.shortcut, FW_NORMAL)]
}

/// The menu's colours: High Contrast's, Windows' own, while it's on; else
/// the app's, for light or dark mode.
fn palette(dark: bool) -> Palette {
    unsafe {
        let mut contrast = HighContrast { size: mem::size_of::<HighContrast>() as u32, flags: 0, scheme: ptr::null_mut() };
        if SystemParametersInfoW(SPI_GETHIGHCONTRAST, contrast.size, (&mut contrast as *mut HighContrast).cast(), 0) != 0
            && contrast.flags & HCF_HIGHCONTRASTON != 0
        {
            let colour = |index: SYS_COLOR_INDEX| {
                let c = GetSysColor(index);
                [c as u8, (c >> 8) as u8, (c >> 16) as u8]
            };
            return Palette::high_contrast(
                colour(COLOR_MENU),
                colour(COLOR_MENUTEXT),
                colour(COLOR_HIGHLIGHT),
                colour(COLOR_HIGHLIGHTTEXT),
                colour(COLOR_GRAYTEXT),
            );
        }
    }
    Palette::new(dark)
}

fn colorref(rgb: [u8; 3]) -> COLORREF {
    rgb[0] as u32 | (rgb[1] as u32) << 8 | (rgb[2] as u32) << 16
}

/// WM_MEASUREITEM: a row's height, and its width for its words. False if
/// it isn't one of the menu's.
pub fn measure(hwnd: HWND, lp: isize) -> bool {
    let mis = unsafe { &mut *(lp as *mut MEASUREITEMSTRUCT) };
    if mis.CtlType != ODT_MENU || mis.itemData == 0 {
        return false;
    }
    OPEN.with(|open| {
        let open = open.borrow();
        let index = unsafe { (*(mis.itemData as *const RowData)).index };
        let Some((open, entry)) = open.as_ref().and_then(|o| Some((o, o.entries.get(index)?))) else {
            return false;
        };
        let m = &open.metrics;
        match entry {
            Entry::Separator => mis.itemHeight = m.separator as u32,
            Entry::Item(item) => {
                let (words, shortcut) = item.words();
                unsafe {
                    let dc = GetDC(hwnd);
                    let words = text_width(dc, open.fonts[item.bold as usize], words);
                    let shortcut = shortcut.map(|s| text_width(dc, open.fonts[2], s));
                    ReleaseDC(hwnd, dc);
                    mis.itemHeight = m.row as u32;
                    mis.itemWidth = m.width(words, shortcut) as u32;
                }
            }
        }
        true
    })
}

unsafe fn text_width(dc: HDC, font: HFONT, text: &str) -> i32 {
    let text: Vec<u16> = text.encode_utf16().collect();
    let mut size = SIZE { cx: 0, cy: 0 };
    unsafe {
        let old = SelectObject(dc, font);
        GetTextExtentPoint32W(dc, text.as_ptr(), text.len() as i32, &mut size);
        SelectObject(dc, old);
    }
    size.cx
}

/// WM_DRAWITEM: paints a row (crate::menu::paint), then its words and
/// shortcut over it. False if it isn't one of the menu's.
pub fn draw(lp: isize) -> bool {
    let dis = unsafe { &*(lp as *const DRAWITEMSTRUCT) };
    if dis.CtlType != ODT_MENU || dis.itemData == 0 {
        return false;
    }
    OPEN.with(|open| {
        let open = open.borrow();
        let index = unsafe { (*(dis.itemData as *const RowData)).index };
        let Some((open, entry)) = open.as_ref().and_then(|o| Some((o, o.entries.get(index)?))) else {
            return false;
        };
        let (m, rc, dc) = (&open.metrics, dis.rcItem, dis.hDC);
        let (w, h) = (rc.right - rc.left, rc.bottom - rc.top);
        let selected = dis.itemState & ODS_SELECTED != 0;
        let px = crate::menu::paint(entry, selected, &open.palette, m, w, h);
        unsafe {
            let mut info: BITMAPINFO = mem::zeroed();
            info.bmiHeader.biSize = mem::size_of::<BITMAPINFOHEADER>() as u32;
            info.bmiHeader.biWidth = w;
            info.bmiHeader.biHeight = -h; // top-down
            info.bmiHeader.biPlanes = 1;
            info.bmiHeader.biBitCount = 32;
            info.bmiHeader.biCompression = BI_RGB;
            SetDIBitsToDevice(dc, rc.left, rc.top, w as u32, h as u32, 0, 0, 0, h as u32, px.as_ptr().cast(), &info, DIB_RGB_COLORS);
            if let Entry::Item(item) = entry {
                let (words, shortcut) = item.words();
                let look = open.palette.look(item, selected);
                let (words_rgb, shortcut_rgb) = (look.words, look.shortcut);
                SetBkMode(dc, TRANSPARENT as i32);
                let old = SelectObject(dc, open.fonts[item.bold as usize]);
                // No & shortcuts in this menu: the words as they are.
                let format = DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX;
                let mut space = RECT { left: rc.left + m.words_x(), top: rc.top, right: rc.right - m.after, bottom: rc.bottom };
                SetTextColor(dc, colorref(words_rgb));
                let words: Vec<u16> = words.encode_utf16().collect();
                DrawTextW(dc, words.as_ptr(), words.len() as i32, &mut space, format);
                if let Some(shortcut) = shortcut {
                    SelectObject(dc, open.fonts[2]);
                    SetTextColor(dc, colorref(shortcut_rgb));
                    let shortcut: Vec<u16> = shortcut.encode_utf16().collect();
                    DrawTextW(dc, shortcut.as_ptr(), shortcut.len() as i32, &mut space, format | DT_RIGHT);
                }
                SelectObject(dc, old);
            }
        }
        true
    })
}
