//! A load configuration for crosscopypaste.exe, so that Windows looks for the
//! DLLs the exe imports in System32 only (`DependentLoadFlags`), never next to
//! it: a portable copy may sit in the Downloads folder, where a web page can
//! have left a DLL named like a system one. Microsoft's linker writes this
//! table itself (/DEPENDENTLOADFLAG); MinGW's ld doesn't, nor does it point the
//! exe's header at one. So the exe carries the table (`LOAD_CONFIG`), and after
//! linking, examples/load_config.rs points the header at it (the Dockerfile
//! runs it). Windows 10 1607 and newer follow it; older ones ignore it.

/// What precedes the table in the exe, so that it can be found there.
pub const MARKER: [u8; 16] = *b"ccopy loadconfig";
/// IMAGE_LOAD_CONFIG_DIRECTORY64's size in the current Windows SDK, as
/// Microsoft's linker writes it.
pub const SIZE: usize = 0x140;
/// LOAD_LIBRARY_SEARCH_SYSTEM32.
pub const SYSTEM32: u16 = 0x800;

/// IMAGE_LOAD_CONFIG_DIRECTORY64. Windows reads it; this app doesn't.
#[repr(C)]
#[allow(dead_code)]
pub struct LoadConfig {
    size: u32,
    time_date_stamp: u32,
    major_version: u16,
    minor_version: u16,
    global_flags_clear: u32,
    global_flags_set: u32,
    critical_section_default_timeout: u32,
    de_commit_free_block_threshold: u64,
    de_commit_total_free_threshold: u64,
    lock_prefix_table: u64,
    maximum_allocation_size: u64,
    virtual_memory_threshold: u64,
    process_affinity_mask: u64,
    process_heap_flags: u32,
    csd_version: u16,
    dependent_load_flags: u16,
    /// From EditList on: all zero (no security cookie, no Control Flow Guard).
    rest: [u64; (SIZE - 0x50) / 8],
}

/// The table, after `MARKER`.
#[repr(C)]
#[allow(dead_code)]
pub struct Marked {
    marker: [u8; 16],
    config: LoadConfig,
}

const _: () = assert!(
    size_of::<LoadConfig>() == SIZE && std::mem::offset_of!(LoadConfig, dependent_load_flags) == 0x4E && std::mem::offset_of!(Marked, config) == 16
);

/// Zero but for its size and where the exe's DLLs come from: every other
/// setting is Windows' default.
pub static LOAD_CONFIG: Marked = Marked {
    marker: MARKER,
    config: LoadConfig {
        size: SIZE as u32,
        time_date_stamp: 0,
        major_version: 0,
        minor_version: 0,
        global_flags_clear: 0,
        global_flags_set: 0,
        critical_section_default_timeout: 0,
        de_commit_free_block_threshold: 0,
        de_commit_total_free_threshold: 0,
        lock_prefix_table: 0,
        maximum_allocation_size: 0,
        virtual_memory_threshold: 0,
        process_affinity_mask: 0,
        process_heap_flags: 0,
        csd_version: 0,
        dependent_load_flags: SYSTEM32,
        rest: [0; (SIZE - 0x50) / 8],
    },
};

/// Points `exe`'s load configuration entry at its `LOAD_CONFIG`, and returns
/// where that is (an RVA). Changes nothing, and fails, unless `exe` is a 64-bit
/// Windows program with the table in it exactly once and no other load
/// configuration. Pointing it there again is fine.
#[cfg(not(windows))]
pub fn patch(exe: &mut [u8]) -> Result<u32, String> {
    /// The data directory's load configuration entry.
    const ENTRY: usize = 10;
    let u16_at = |at: usize| exe.get(at..at + 2).map(|b| u16::from_le_bytes([b[0], b[1]]));
    let u32_at = |at: usize| exe.get(at..at + 4).map(|b| u32::from_le_bytes([b[0], b[1], b[2], b[3]]));
    let bad = |what: &str| format!("not a 64-bit Windows program ({what})");
    let pe = u32_at(0x3C).ok_or_else(|| bad("too short"))? as usize;
    if exe.get(pe..pe + 4) != Some(b"PE\0\0") {
        return Err(bad("no PE header"));
    }
    let sections = u16_at(pe + 6).ok_or_else(|| bad("no file header"))? as usize;
    let optional = pe + 24;
    let optional_size = u16_at(pe + 20).ok_or_else(|| bad("no file header"))? as usize;
    if u16_at(optional) != Some(0x20B) {
        return Err(bad("not PE32+"));
    }
    if u32_at(optional + 108).is_none_or(|n| n as usize <= ENTRY) || 112 + 8 * (ENTRY + 1) > optional_size {
        return Err(bad("no load configuration entry"));
    }
    let entry = optional + 112 + 8 * ENTRY;

    // The table: right after the marker, as it was built.
    let found: Vec<usize> = (0..(exe.len() + 1).saturating_sub(16 + SIZE))
        .filter(|&i| exe[i..i + 16] == MARKER)
        .map(|i| i + 16)
        .filter(|&at| u32_at(at) == Some(SIZE as u32) && u16_at(at + 0x4E) == Some(SYSTEM32))
        .collect();
    let at = match found[..] {
        [at] => at,
        [] => return Err("the load configuration table isn't in it".into()),
        _ => return Err("the load configuration table is in it more than once".into()),
    };
    // Where it is once loaded: from the section it's in.
    let rva = (0..sections)
        .map(|i| optional + optional_size + 40 * i)
        .find_map(|s| {
            let (virtual_size, address, raw_size, raw) = (u32_at(s + 8)? as usize, u32_at(s + 12)?, u32_at(s + 16)? as usize, u32_at(s + 20)? as usize);
            (raw <= at && at + SIZE <= raw + raw_size.min(virtual_size)).then(|| address + (at - raw) as u32)
        })
        .ok_or("the load configuration table isn't in a section")?;
    if rva % 8 != 0 {
        return Err("the load configuration table isn't aligned".into());
    }
    match (u32_at(entry), u32_at(entry + 4)) {
        (Some(0), Some(0)) => {}
        (Some(r), Some(s)) if r == rva && s == SIZE as u32 => return Ok(rva),
        _ => return Err("it has another load configuration".into()),
    }
    exe[entry..entry + 4].copy_from_slice(&rva.to_le_bytes());
    exe[entry + 4..entry + 8].copy_from_slice(&(SIZE as u32).to_le_bytes());
    Ok(rva)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A 64-bit Windows program's headers, with one section (`.rdata`, at RVA
    /// 0x2000, from 0x400 in the file) holding `data`.
    fn exe(data: &[u8]) -> Vec<u8> {
        let mut b = vec![0u8; 0x400];
        b[0..2].copy_from_slice(b"MZ");
        b[0x3C..0x40].copy_from_slice(&0x80u32.to_le_bytes());
        b[0x80..0x84].copy_from_slice(b"PE\0\0");
        b[0x84..0x86].copy_from_slice(&0x8664u16.to_le_bytes());
        b[0x86..0x88].copy_from_slice(&1u16.to_le_bytes());
        b[0x94..0x96].copy_from_slice(&240u16.to_le_bytes());
        let optional = 0x98;
        b[optional..optional + 2].copy_from_slice(&0x20Bu16.to_le_bytes());
        b[optional + 108..optional + 112].copy_from_slice(&16u32.to_le_bytes());
        let s = optional + 240;
        b[s..s + 6].copy_from_slice(b".rdata");
        let size = data.len().next_multiple_of(0x200) as u32;
        for (at, v) in [(8, data.len() as u32), (12, 0x2000), (16, size), (20, 0x400)] {
            b[s + at..s + at + 4].copy_from_slice(&v.to_le_bytes());
        }
        b.extend_from_slice(data);
        b.resize(0x400 + size as usize, 0);
        b
    }

    fn table() -> &'static [u8] {
        unsafe { std::slice::from_raw_parts((&raw const LOAD_CONFIG).cast::<u8>(), size_of::<Marked>()) }
    }

    fn entry(exe: &[u8]) -> (u32, u32) {
        let at = 0x98 + 112 + 8 * 10;
        (u32::from_le_bytes(exe[at..at + 4].try_into().unwrap()), u32::from_le_bytes(exe[at + 4..at + 8].try_into().unwrap()))
    }

    #[test]
    fn the_table_is_as_windows_reads_it() {
        let t = table();
        assert_eq!(&t[..16], &MARKER);
        assert_eq!(&t[16..20], &(SIZE as u32).to_le_bytes());
        assert_eq!(&t[16 + 0x4E..16 + 0x50], &0x800u16.to_le_bytes());
        assert!(t[20..16 + 0x4E].iter().chain(&t[16 + 0x50..]).all(|&b| b == 0), "everything else is Windows' default");
    }

    #[test]
    fn points_the_header_at_the_table() {
        let mut e = exe(&[&[7; 0x18][..], table(), &[7; 8]].concat());
        assert_eq!(patch(&mut e), Ok(0x2000 + 0x18 + 16));
        assert_eq!(entry(&e), (0x2028, SIZE as u32));
        let once = e.clone();
        assert_eq!(patch(&mut e), Ok(0x2028), "again: nothing changes");
        assert_eq!(e, once);
    }

    #[test]
    fn refuses_what_it_cant_be_sure_of() {
        let refused = |mut e: Vec<u8>| {
            let before = e.clone();
            let r = patch(&mut e);
            assert_eq!(e, before, "nothing changed");
            r.unwrap_err()
        };
        assert!(refused(exe(&[0; 64])).contains("isn't in it"));
        assert!(refused(exe(&[table(), table()].concat())).contains("more than once"));
        assert!(refused(exe(&[&[0; 4][..], table()].concat())).contains("aligned"));
        let mut other = exe(table());
        other[0x98 + 112 + 80..0x98 + 112 + 84].copy_from_slice(&0x3000u32.to_le_bytes());
        assert!(refused(other).contains("another load configuration"));
        let mut pe32 = exe(table());
        pe32[0x98] = 0x0B;
        pe32[0x99] = 0x01;
        assert!(refused(pe32).contains("not PE32+"));
        assert!(refused(b"MZ".to_vec()).contains("too short"));
    }
}
