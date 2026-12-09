//! The window's generated code (ui/app.slint), and helpers to fill it.

use crate::icon::{self, Badge};
use slint::{Image, ModelRc, Rgba8Pixel, SharedPixelBuffer, SharedString, VecModel};

slint::include_modules!();

/// The hotkeys, in the order the window shows them (two per row).
pub const HOTKEY_ROWS: [(&str, &str); 4] = [
    ("Send selection", "Sends what you’ve selected"),
    ("Receive and paste", "Pastes the latest clip"),
    ("Send clipboard", "Sends the clipboard as it is"),
    ("Receive", "Latest clip to the clipboard"),
];

/// "Clear the clipboard after receiving": seconds per choice.
pub const CLEAR_AFTER: [u32; 6] = [0, 30, 60, 120, 300, 600];

/// The app's icon, drawn at `size` pixels.
pub fn logo(size: u32) -> Image {
    let px = icon::rgba(size, Badge::None);
    Image::from_rgba8(SharedPixelBuffer::<Rgba8Pixel>::clone_from_slice(&px, size, size))
}

/// The hotkeys' rows, from their labels like "Ctrl+Alt+Shift+C" (None: off).
pub fn hotkey_rows(labels: &[Option<String>; 4]) -> ModelRc<HotkeyRow> {
    let rows: Vec<HotkeyRow> = HOTKEY_ROWS
        .iter()
        .zip(labels)
        .map(|((title, detail), label)| HotkeyRow { title: (*title).into(), detail: (*detail).into(), keys: keys(label.as_deref()) })
        .collect();
    ModelRc::new(VecModel::from(rows))
}

fn keys(label: Option<&str>) -> ModelRc<SharedString> {
    let caps: Vec<SharedString> = label.map(|l| l.split('+').map(SharedString::from).collect()).unwrap_or_default();
    ModelRc::new(VecModel::from(caps))
}

/// The options of a choice list, and where `value` is in it (added if it's
/// a custom value from config.ini).
pub fn clear_after_choice(seconds: u32) -> (ModelRc<SharedString>, i32) {
    let mut options: Vec<SharedString> =
        ["Never", "After 30 seconds", "After 1 minute", "After 2 minutes", "After 5 minutes", "After 10 minutes"].map(SharedString::from).into();
    let index = match CLEAR_AFTER.iter().position(|&s| s == seconds) {
        Some(i) => i,
        None => {
            options.push(format!("After {seconds} seconds").into());
            options.len() - 1
        }
    };
    (ModelRc::new(VecModel::from(options)), index as i32)
}

/// Pictures of the window's screens, rendered by the same code as on Windows
/// (with Inter standing in for Segoe UI), to review the UI on any machine:
///   cargo test snapshots -- --ignored     (PNGs in $CCOPY_SNAPSHOT_DIR or target/snapshots)
#[cfg(all(test, not(windows)))]
mod snapshots {
    use super::*;
    use slint::platform::software_renderer::{MinimalSoftwareWindow, RepaintBufferType};
    use slint::platform::{Platform, WindowAdapter, WindowEvent};
    use slint::{ComponentHandle, PhysicalSize, Rgb8Pixel};
    use std::rc::Rc;

    struct Headless(Rc<MinimalSoftwareWindow>);

    impl Platform for Headless {
        fn create_window_adapter(&self) -> Result<Rc<dyn WindowAdapter>, slint::PlatformError> {
            Ok(self.0.clone())
        }
    }

    fn render(window: &MinimalSoftwareWindow, app: &AppWindow, path: &std::path::Path, w: u32, h: u32) {
        window.set_size(PhysicalSize::new(w, h));
        app.show().unwrap();
        slint::platform::update_timers_and_animations();
        window.request_redraw();
        let mut buffer = vec![Rgb8Pixel::default(); (w * h) as usize];
        window.draw_if_needed(|renderer| {
            renderer.render(&mut buffer, w as usize);
        });
        let file = std::fs::File::create(path).unwrap();
        let mut png = png::Encoder::new(std::io::BufWriter::new(file), w, h);
        png.set_color(png::ColorType::Rgb);
        let bytes: Vec<u8> = buffer.iter().flat_map(|p| [p.r, p.g, p.b]).collect();
        png.write_header().unwrap().write_image_data(&bytes).unwrap();
    }

    #[test]
    #[ignore = "writes pictures of the window: cargo test snapshots -- --ignored"]
    fn snapshots() {
        let window = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
        slint::platform::set_platform(Box::new(Headless(window.clone()))).unwrap();
        window.dispatch_event(WindowEvent::ScaleFactorChanged { scale_factor: 1.0 });
        let dir = std::path::PathBuf::from(std::env::var("CCOPY_SNAPSHOT_DIR").unwrap_or_else(|_| "target/snapshots".into()));
        std::fs::create_dir_all(&dir).unwrap();

        let app = AppWindow::new().unwrap();
        app.global::<Theme>().set_font("Inter".into());
        app.global::<Theme>().set_mono("JetBrains Mono".into());
        app.set_logo(logo(88));
        app.set_version("0.3.0".into());
        let hk = |s: &str| Some(s.to_string());
        app.set_hotkeys(hotkey_rows(&[hk("Ctrl+Alt+Shift+C"), hk("Ctrl+Alt+Shift+V"), hk("Ctrl+Alt+Shift+S"), hk("Ctrl+Alt+Shift+R")]));
        app.set_send_hotkey("Ctrl+Alt+Shift+S".into());
        app.set_receive_hotkey("Ctrl+Alt+Shift+R".into());
        let (options, index) = clear_after_choice(0);
        app.set_clear_after_options(options);
        app.set_clear_after(index);
        app.set_hide_after(2);
        app.set_notify(true);
        app.set_autostart(true);

        // Cross Copy Paste Cloud: signing in, and on a full plan.
        app.set_screen(Screen::Setup);
        app.set_email("ana@example.com".into());
        app.set_password("Correct horse 7".into());
        app.set_passkeys(true);
        render(&window, &app, &dir.join("cloud-sign-in.png"), 920, 800);
        // A mistake in config.ini: said above the card.
        app.set_setup_notice("The server address “htps://clips.example.com” should look like https://192.168.1.10:8443".into());
        render(&window, &app, &dir.join("settings-problem.png"), 920, 920);
        app.set_setup_notice("".into());
        app.set_plan_full("Your free plan has room for 3 devices, and they’re all in use. Remove one you don’t use any more, or go Premium.".into());
        render(&window, &app, &dir.join("cloud-plan-full.png"), 920, 880);
        app.set_plan_full("".into());

        // Signed in with a passkey that can't unlock: the password, once.
        app.set_cloud_step(4);
        app.set_unlock_email("ana@example.com".into());
        app.set_password("Correct horse 7".into());
        render(&window, &app, &dir.join("cloud-unlock.png"), 920, 720);

        // Creating an account: the code, then a password.
        app.set_cloud_step(2);
        app.set_code("48291".into());
        app.set_resend_wait("No email? Send a new one in 0:42".into());
        render(&window, &app, &dir.join("cloud-sign-up-code.png"), 920, 720);
        app.set_cloud_step(3);
        app.set_new_password("Correct horse 7".into());
        app.set_rule_length(true);
        app.set_rule_upper(true);
        app.set_rule_lower(true);
        app.set_rule_digit(true);
        app.set_rules_met(4);
        render(&window, &app, &dir.join("cloud-sign-up-password.png"), 920, 860);
        app.set_cloud_step(0);

        // Setting up with your own server.
        app.set_own_server(true);
        app.set_setup_code("ccopy2-eyJ2IjoxLCJ1IjoiaHR0cHM6Ly9jbGlwcy5leGFtcGxlLmNvbSIsInQiOiJleGFtcGxlIn0".into());
        app.set_setup_hint("For Windows desktop on clips.example.com · 8 min left".into());
        render(&window, &app, &dir.join("setup.png"), 920, 700);
        app.set_setup_notice("Its saved sign-in is damaged. Set this PC up again.".into());
        render(&window, &app, &dir.join("settings-problem-own.png"), 920, 820);
        app.set_setup_notice("".into());
        // Again, from a PC that's set up.
        app.set_can_cancel(true);
        render(&window, &app, &dir.join("setup-again.png"), 920, 700);
        app.set_can_cancel(false);

        // Whose account is it?
        app.set_screen(Screen::Join);
        app.set_join_account("bob@example.com".into());
        app.set_join_host("crosscopypaste.com".into());
        app.set_join_leaves("ana@example.com".into());
        render(&window, &app, &dir.join("join.png"), 920, 700);
        // The same server of your own, with another certificate.
        app.set_join_account("Your own server".into());
        app.set_join_host("192.168.1.10:8443".into());
        app.set_join_leaves("".into());
        app.set_join_certificate_changed(true);
        render(&window, &app, &dir.join("join-certificate.png"), 920, 700);
        app.set_join_certificate_changed(false);

        // Set up.
        app.set_screen(Screen::Home);
        app.set_ready(true);
        app.set_status_text("Ready ·".into());
        app.set_host("clips.example.com".into());
        app.set_device_name("Windows desktop".into());
        app.set_via("web".into());
        app.set_has_last(true);
        app.set_last_name("Pixel 9".into());
        app.set_last_app("Android app".into());
        app.set_last_detail("2 min ago · 87 characters".into());
        render(&window, &app, &dir.join("home-dark.png"), 920, 800);

        // Set up at the server's home address.
        app.global::<Theme>().set_dark(false);
        app.set_host("192.168.1.10:8443".into());
        app.set_via("local".into());
        render(&window, &app, &dir.join("home-light.png"), 920, 800);

        app.global::<Theme>().set_dark(true);
        app.set_host("clips.example.com".into());
        app.set_via("web".into());
        app.set_problem_title("This PC was removed".into());
        app.set_problem_detail("It was revoked in the web UI, or the secret was changed. Set it up again to keep using it.".into());
        app.set_problem_action("Set up again".into());
        render(&window, &app, &dir.join("removed.png"), 920, 800);

        app.set_problem_title("".into());
        app.set_ready(false);
        app.set_status_text("Can't reach".into());
        app.set_renaming(true);
        app.set_name_draft("Windows desktop".into());
        app.set_last_name("A device with a very long name that doesn't fit".into());
        render(&window, &app, &dir.join("unreachable-renaming.png"), 920, 800);

        // Signed in to the Cloud: the account, with Go Premium on the free plan.
        app.set_renaming(false);
        app.set_ready(true);
        app.set_status_text("Ready ·".into());
        app.set_host("crosscopypaste.com".into());
        app.set_via("".into());
        app.set_last_name("Pixel 9".into());
        app.set_cloud(true);
        app.set_account_email("ana@example.com".into());
        app.set_account_initial("A".into());
        app.set_account_plan("Free plan · 2 of 3 devices".into());
        app.set_premium_offer(true);
        render(&window, &app, &dir.join("home-cloud-dark.png"), 920, 860);

        // Sending: a ring on the tile, "Sending…" under it.
        app.set_sending(true);
        render(&window, &app, &dir.join("home-cloud-sending.png"), 920, 860);
        app.set_sending(false);
        app.global::<Theme>().set_dark(false);
        render(&window, &app, &dir.join("home-cloud-light.png"), 920, 860);
        app.global::<Theme>().set_dark(true);

        // On Premium, and while the Cloud can't be reached in the narrowest window.
        app.set_premium_offer(false);
        app.set_premium(true);
        render(&window, &app, &dir.join("home-cloud-premium.png"), 920, 860);
        render(&window, &app, &dir.join("home-cloud-narrow.png"), 880, 860);
        app.set_ready(false);
        app.set_status_text("Can't reach".into());
        render(&window, &app, &dir.join("home-cloud-unreachable.png"), 880, 860);
        app.set_ready(true);

        // A certificate that isn't trusted (a Wi-Fi sign-in page, say): the
        // sign-in is kept, with the amber card above Send and Receive.
        app.set_premium(false);
        app.set_premium_offer(true);
        app.set_cert_warning(true);
        app.set_status_text("Can’t connect ·".into());
        render(&window, &app, &dir.join("home-cloud-cert.png"), 920, 1060);
        app.global::<Theme>().set_dark(false);
        render(&window, &app, &dir.join("home-cloud-cert-light.png"), 920, 1060);
        app.global::<Theme>().set_dark(true);
        app.set_cert_warning(false);
        app.set_premium_offer(false);
        app.set_premium(true);
        app.set_status_text("Ready ·".into());

        // Deleting the account.
        app.set_deleting(true);
        app.set_delete_password("Correct horse 7".into());
        render(&window, &app, &dir.join("delete-account.png"), 920, 860);
    }
}
