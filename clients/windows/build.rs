//! Compiles the window (ui/app.slint) and embeds the icon (drawn by
//! src/icon.rs), an application manifest, version info and, when the
//! Dockerfile made them, the crates' licenses (notices.sh) into crosscopypaste.exe.

#[path = "src/icon.rs"]
#[allow(dead_code)]
mod icon;

use std::{env, fs, path::PathBuf};

fn main() {
    println!("cargo:rerun-if-changed=src/icon.rs");
    println!("cargo:rerun-if-changed=build.rs");
    // The window, for every target (elsewhere it's only rendered to pictures).
    slint_build::compile("ui/app.slint").unwrap();
    if env::var("CARGO_CFG_TARGET_OS").as_deref() != Ok("windows") {
        return;
    }
    let out = PathBuf::from(env::var("OUT_DIR").unwrap());
    let version = env::var("CARGO_PKG_VERSION").unwrap();
    let mut nums: Vec<u32> = version.split(['.', '-']).filter_map(|p| p.parse().ok()).collect();
    nums.resize(4, 0);
    let (v_commas, v_dots) = (format!("{},{},{},{}", nums[0], nums[1], nums[2], nums[3]), format!("{}.{}.{}.{}", nums[0], nums[1], nums[2], nums[3]));

    const ICO_SIZES: [u32; 8] = [16, 20, 24, 32, 40, 48, 64, 256];
    let ico = out.join("ccopy.ico");
    fs::write(&ico, icon::ico_file(&ICO_SIZES, |s| icon::rgba(s, icon::Badge::None))).unwrap();
    // The installer's own icon; the Dockerfile hands it to makensis.
    fs::write(out.join("setup.ico"), icon::ico_file(&ICO_SIZES, icon::setup_rgba)).unwrap();

    let manifest = out.join("ccopy.manifest");
    fs::write(
        &manifest,
        format!(
            r#"<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="com.crosscopypaste" version="{v_dots}"/>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application><supportedOS Id="{{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}}"/></application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    </windowsSettings>
  </application>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security>
  </trustInfo>
</assembly>
"#
        ),
    )
    .unwrap();

    let esc = |p: &PathBuf| p.display().to_string().replace('\\', "\\\\");
    // The licenses of the crates in the app, inside the exe too: the portable
    // copy comes without a file of them.
    println!("cargo:rerun-if-env-changed=CCOPY_NOTICES");
    let notices = env::var("CCOPY_NOTICES").ok().filter(|p| !p.is_empty()).map(PathBuf::from);
    if let Some(n) = &notices {
        println!("cargo:rerun-if-changed={}", n.display());
    }
    let notices = notices.map(|n| format!("NOTICES RCDATA \"{}\"\n", esc(&n))).unwrap_or_default();
    let rc = out.join("ccopy.rc");
    fs::write(
        &rc,
        format!(
            r#"1 ICON "{ico}"
1 24 "{manifest}"
{notices}1 VERSIONINFO
FILEVERSION {v_commas}
PRODUCTVERSION {v_commas}
FILEOS 0x40004
FILETYPE 0x1
BEGIN
  BLOCK "StringFileInfo"
  BEGIN
    BLOCK "040904B0"
    BEGIN
      VALUE "CompanyName", "Cross Copy Paste"
      VALUE "FileDescription", "Cross Copy Paste"
      VALUE "FileVersion", "{version}"
      VALUE "InternalName", "crosscopypaste"
      VALUE "OriginalFilename", "crosscopypaste.exe"
      VALUE "ProductName", "Cross Copy Paste"
      VALUE "ProductVersion", "{version}"
    END
  END
  BLOCK "VarFileInfo"
  BEGIN
    VALUE "Translation", 0x409, 1200
  END
END
"#,
            ico = esc(&ico),
            manifest = esc(&manifest),
        ),
    )
    .unwrap();
    embed_resource::compile(&rc, embed_resource::NONE).manifest_required().unwrap();
}
