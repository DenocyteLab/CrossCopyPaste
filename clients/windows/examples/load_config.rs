//! After linking: points crosscopypaste.exe's header at the load configuration
//! it carries (src/load_config.rs), so that Windows looks for its DLLs in
//! System32 only. The Dockerfile runs it:
//!   cargo run --example load_config -- target/x86_64-pc-windows-gnu/release/crosscopypaste.exe

#[path = "../src/load_config.rs"]
#[allow(dead_code)]
mod load_config;

fn main() {
    let Some(path) = std::env::args().nth(1) else {
        eprintln!("usage: load_config EXE");
        std::process::exit(2);
    };
    let done = std::fs::read(&path).map_err(|e| e.to_string()).and_then(|mut exe| {
        let rva = load_config::patch(&mut exe)?;
        std::fs::write(&path, &exe).map_err(|e| e.to_string())?;
        Ok(rva)
    });
    match done {
        Ok(rva) => println!("{path}: its DLLs come from System32 only (load configuration at RVA 0x{rva:x})"),
        Err(e) => {
            eprintln!("{path}: {e}");
            std::process::exit(1);
        }
    }
}
