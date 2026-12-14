//! The app icon, drawn in code so every size is crisp: an orange page behind
//! a yellow one with a folded corner, each tilted, with charcoal lines;
//! optionally a status badge. Also the installer's icon: the same pages rising
//! out of an open box. Geometry is scripts/icon.py's. Also writes .ico
//! files (used by build.rs). Pure Rust, no Windows APIs.

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Badge {
    None,
    Ok,
    Error,
    /// A clip on its way out: a blue ↗.
    Sending,
    /// A clip on its way in: a blue ↙.
    Receiving,
    /// The server can't be reached: an orange dot, until it can.
    Offline,
    /// A newer version is known: a small orange dot at the top right, until
    /// it's installed.
    Update,
}

type Rgba = [f32; 4]; // premultiplied

const ORANGE: [f32; 3] = [254.0 / 255.0, 160.0 / 255.0, 1.0 / 255.0]; // #FEA001
const YELLOW: [f32; 3] = [254.0 / 255.0, 226.0 / 255.0, 123.0 / 255.0]; // #FEE27B
const INK: [f32; 3] = [56.0 / 255.0, 56.0 / 255.0, 56.0 / 255.0]; // #383838
const GREEN: [f32; 3] = [0.086, 0.639, 0.290]; // #16A34A
const RED: [f32; 3] = [0.863, 0.149, 0.149]; // #DC2626
const BLUE: [f32; 3] = [37.0 / 255.0, 99.0 / 255.0, 235.0 / 255.0]; // #2563EB
const AMBER: [f32; 3] = [234.0 / 255.0, 88.0 / 255.0, 12.0 / 255.0]; // #EA580C
const WHITE: [f32; 3] = [1.0, 1.0, 1.0];
// The installer icon's box: dark inside, lit from the right.
const INSIDE_TOP: [f32; 3] = [124.0 / 255.0, 58.0 / 255.0, 10.0 / 255.0]; // #7C3A0A
const INSIDE_BOTTOM: [f32; 3] = [154.0 / 255.0, 74.0 / 255.0, 12.0 / 255.0]; // #9A4A0C
const LEFT_TOP: [f32; 3] = [245.0 / 255.0, 158.0 / 255.0, 11.0 / 255.0]; // #F59E0B
const LEFT_BOTTOM: [f32; 3] = [194.0 / 255.0, 97.0 / 255.0, 12.0 / 255.0]; // #C2610C
const RIGHT_TOP: [f32; 3] = [252.0 / 255.0, 211.0 / 255.0, 77.0 / 255.0]; // #FCD34D
const RIGHT_BOTTOM: [f32; 3] = LEFT_TOP;
const RIM: [f32; 3] = [255.0 / 255.0, 231.0 / 255.0, 168.0 / 255.0]; // #FFE7A8

/// Renders a `size`×`size` icon as straight (non-premultiplied) RGBA bytes.
pub fn rgba(size: u32, badge: Badge) -> Vec<u8> {
    render(size, |u, v| shade(u, v, badge))
}

/// The installer's icon (the Setup .exe), so it doesn't look like the app:
/// the two pages rising out of an open box, Windows 11 style (no tile, a
/// slight 3D view, soft shading).
#[allow(dead_code)]
pub fn setup_rgba(size: u32) -> Vec<u8> {
    render(size, setup_shade)
}

/// Supersamples `shade(u, v)` (`u`, `v` in 0..1) into straight RGBA bytes.
fn render(size: u32, shade: impl Fn(f32, f32) -> Rgba) -> Vec<u8> {
    const SS: u32 = 5; // supersampling per axis
    let n = size as usize;
    let mut out = vec![0u8; n * n * 4];
    for y in 0..size {
        for x in 0..size {
            let mut acc = [0f32; 4];
            for sy in 0..SS {
                for sx in 0..SS {
                    let u = (x as f32 + (sx as f32 + 0.5) / SS as f32) / size as f32;
                    let v = (y as f32 + (sy as f32 + 0.5) / SS as f32) / size as f32;
                    let c = shade(u, v);
                    for i in 0..4 {
                        acc[i] += c[i];
                    }
                }
            }
            let k = (SS * SS) as f32;
            let a = acc[3] / k;
            let i = (y as usize * n + x as usize) * 4;
            if a > 0.0 {
                for ch in 0..3 {
                    out[i + ch] = ((acc[ch] / k / a).clamp(0.0, 1.0) * 255.0).round() as u8;
                }
            }
            out[i + 3] = (a.clamp(0.0, 1.0) * 255.0).round() as u8;
        }
    }
    out
}

/// `u`, `v` in 0..1; shapes are given on the 512 grid.
fn shade(u: f32, v: f32, badge: Badge) -> Rgba {
    let mut c = [0.0; 4];
    pages(&mut c, u * 512.0, v * 512.0);
    // The update dot: about a quarter of the icon, in its top right corner,
    // in the app's orange, with a thin transparent ring (the taskbar shows
    // through) to set it apart from the pages.
    if badge == Badge::Update {
        let (cx, cy, r) = (0.86, 0.14, 0.14);
        let d = ((u - cx).powi(2) + (v - cy).powi(2)).sqrt();
        if d < r + 0.06 {
            c = [0.0; 4];
        }
        if d < r {
            over(&mut c, ORANGE, 1.0);
        }
        return c;
    }
    // The badge: about 60% of the icon, so its glyph reads even at 16 px.
    let (cx, cy, r) = (0.69, 0.69, 0.31);
    if badge != Badge::None {
        let d = ((u - cx).powi(2) + (v - cy).powi(2)).sqrt();
        if d < r + 0.045 {
            c = [0.0; 4]; // a transparent ring separates the badge from the pages
        }
        if d < r {
            over(&mut c, match badge { Badge::Ok => GREEN, Badge::Error => RED, Badge::Offline => AMBER, _ => BLUE }, 1.0);
            // The glyph, in the badge's own units: centre 0,0, radius 1.
            let (gu, gv) = ((u - cx) / r, (v - cy) / r);
            let near = |segs: &[(f32, f32, f32, f32)], w: f32| segs.iter().any(|&(ax, ay, bx, by)| seg_dist(gu, gv, ax, ay, bx, by) < w);
            let glyph = match badge {
                Badge::Ok => near(&[(-0.4375, 0.021, -0.125, 0.333), (-0.125, 0.333, 0.458, -0.3125)], 0.167),
                Badge::Error => near(&[(0.0, -0.479, 0.0, 0.104)], 0.175) || (gu.powi(2) + (gv - 0.479).powi(2)).sqrt() < 0.1875,
                Badge::Sending => near(&[(-0.36, 0.36, 0.34, -0.34), (-0.22, -0.36, 0.36, -0.36), (0.36, -0.36, 0.36, 0.22)], 0.15),
                Badge::Receiving => near(&[(0.36, -0.36, -0.34, 0.34), (0.22, 0.36, -0.36, 0.36), (-0.36, 0.36, -0.36, -0.22)], 0.15),
                Badge::Offline | Badge::Update | Badge::None => false,
            };
            if glyph {
                over(&mut c, WHITE, 1.0);
            }
        }
    }
    c
}

/// A page as scripts/icon.py draws it, tilted around its middle.
struct Page {
    x: f32,
    y: f32,
    w: f32,
    h: f32,
    tilt: f32,       // degrees, clockwise
    fold: f32,       // the folded top right corner; 0 for none
    lines: [(f32, f32, f32); 2], // from x, to x, at y
}

const BACK: Page = Page { x: 20.0, y: 96.0, w: 300.0, h: 392.0, tilt: -9.0, fold: 0.0, lines: [(86.0, 200.0, 262.0), (86.0, 200.0, 352.0)] };
const FRONT: Page = Page { x: 168.0, y: 30.0, w: 316.0, h: 404.0, tilt: 6.0, fold: 104.0, lines: [(238.0, 412.0, 226.0), (238.0, 350.0, 316.0)] };
const RADIUS: f32 = 62.0;
const FOLD_RADIUS: f32 = 43.68;
const LINE: f32 = 34.0;
/// What fills the 512 grid with it: scale, then move.
const SCALE: f32 = 1.03804;
const MOVE: (f32, f32) = (-0.148, -14.332);

impl Page {
    fn draw(&self, c: &mut Rgba, x: f32, y: f32, color: [f32; 3]) {
        // To the page's own coordinates: undo the move and the tilt.
        let (px, py) = ((x - MOVE.0) / SCALE, (y - MOVE.1) / SCALE);
        let (mx, my) = (self.x + self.w / 2.0, self.y + self.h / 2.0);
        let (sin, cos) = (-self.tilt).to_radians().sin_cos();
        let (u, v) = (mx + (px - mx) * cos - (py - my) * sin, my + (px - mx) * sin + (py - my) * cos);
        let (x1, y1) = (self.x + self.w, self.y + self.h);
        let folded = self.fold > 0.0 && u > x1 - self.fold && v < self.y + self.fold;
        let on = if folded {
            // The corner is cut off: only what's left of its slope.
            u <= x1 && v >= self.y && u - (x1 - self.fold) <= v - self.y
        } else {
            in_rrect(u, v, self.x, self.y, x1, y1, RADIUS)
        };
        if !on {
            return;
        }
        over(c, color, 1.0);
        if folded {
            // What's folded over, round where the crease turns.
            let (fx, fy) = (x1 - self.fold, self.y + self.fold);
            let (cx, cy) = (fx + FOLD_RADIUS, fy - FOLD_RADIUS);
            if u >= cx || v <= cy || (u - cx).powi(2) + (v - cy).powi(2) <= FOLD_RADIUS * FOLD_RADIUS {
                over(c, ORANGE, 1.0);
            }
        }
        if self.lines.iter().any(|&(a, b, at)| seg_dist(u, v, a, at, b, at) <= LINE / 2.0) {
            over(c, INK, 1.0);
        }
    }
}

/// The two pages, the whole icon at `x`, `y` on the 512 grid.
fn pages(c: &mut Rgba, x: f32, y: f32) {
    BACK.draw(c, x, y, ORANGE);
    FRONT.draw(c, x, y, YELLOW);
}

// The installer icon's box on the 512 grid, seen from its front corner: its
// open top (the inside, behind the pages), then its left and right faces.
const BOX_INSIDE: [(f32, f32); 4] = [(256.0, 168.0), (440.0, 244.0), (256.0, 320.0), (72.0, 244.0)];
const BOX_LEFT: [(f32, f32); 4] = [(72.0, 244.0), (256.0, 320.0), (256.0, 504.0), (72.0, 424.0)];
const BOX_RIGHT: [(f32, f32); 4] = [(440.0, 244.0), (256.0, 320.0), (256.0, 504.0), (440.0, 424.0)];

fn setup_shade(u: f32, v: f32) -> Rgba {
    let (x, y) = (u * 512.0, v * 512.0);
    let mut c = [0.0; 4];
    if in_convex(x, y, &BOX_INSIDE) {
        over(&mut c, mix(INSIDE_TOP, INSIDE_BOTTOM, (y - 168.0) / 152.0), 1.0);
    }
    // The pages at 208/512 of their size, rising out of the box.
    const AT: (f32, f32) = (152.0, 10.0);
    const SIZE: f32 = 208.0 / 512.0;
    pages(&mut c, (x - AT.0) / SIZE, (y - AT.1) / SIZE);
    if in_convex(x, y, &BOX_LEFT) {
        over(&mut c, mix(LEFT_TOP, LEFT_BOTTOM, (y - 244.0) / 260.0), 1.0);
    }
    if in_convex(x, y, &BOX_RIGHT) {
        over(&mut c, mix(RIGHT_TOP, RIGHT_BOTTOM, (y - 244.0) / 260.0), 1.0);
    }
    // A light rim along the front edges of the opening.
    if seg_dist(x, y, 72.0, 244.0, 256.0, 320.0) <= 3.0 || seg_dist(x, y, 256.0, 320.0, 440.0, 244.0) <= 3.0 {
        over(&mut c, RIM, 0.6);
    }
    c
}

fn over(dst: &mut Rgba, rgb: [f32; 3], a: f32) {
    for i in 0..3 {
        dst[i] = rgb[i] * a + dst[i] * (1.0 - a);
    }
    dst[3] = a + dst[3] * (1.0 - a);
}

fn in_rrect(u: f32, v: f32, x0: f32, y0: f32, x1: f32, y1: f32, r: f32) -> bool {
    if u < x0 || u > x1 || v < y0 || v > y1 {
        return false;
    }
    let cx = u.clamp(x0 + r, x1 - r);
    let cy = v.clamp(y0 + r, y1 - r);
    (u - cx).powi(2) + (v - cy).powi(2) <= r * r
}

/// Whether (`x`, `y`) is inside a convex polygon, whichever way it winds.
fn in_convex(x: f32, y: f32, pts: &[(f32, f32)]) -> bool {
    let mut sign = 0.0;
    for (i, &(ax, ay)) in pts.iter().enumerate() {
        let (bx, by) = pts[(i + 1) % pts.len()];
        let cross = (bx - ax) * (y - ay) - (by - ay) * (x - ax);
        if cross * sign < 0.0 {
            return false;
        }
        if cross != 0.0 {
            sign = cross;
        }
    }
    true
}

fn mix(a: [f32; 3], b: [f32; 3], t: f32) -> [f32; 3] {
    let t = t.clamp(0.0, 1.0);
    [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t]
}

/// How far (px, py) is from the line from (ax, ay) to (bx, by); the menu's icons use it too.
pub(crate) fn seg_dist(px: f32, py: f32, ax: f32, ay: f32, bx: f32, by: f32) -> f32 {
    let (dx, dy) = (bx - ax, by - ay);
    let t = (((px - ax) * dx + (py - ay) * dy) / (dx * dx + dy * dy)).clamp(0.0, 1.0);
    ((px - ax - t * dx).powi(2) + (py - ay - t * dy).powi(2)).sqrt()
}

/// A multi-resolution .ico file (32-bit BMP entries) of what `draw(size)`
/// renders as straight RGBA. Used by build.rs.
#[allow(dead_code)]
pub fn ico_file(sizes: &[u32], draw: impl Fn(u32) -> Vec<u8>) -> Vec<u8> {
    let images: Vec<Vec<u8>> = sizes.iter().map(|&s| bmp_entry(s, &draw(s))).collect();
    let mut out = Vec::new();
    out.extend_from_slice(&[0, 0, 1, 0]);
    out.extend_from_slice(&(sizes.len() as u16).to_le_bytes());
    let mut offset = 6 + 16 * sizes.len() as u32;
    for (&s, img) in sizes.iter().zip(&images) {
        let dim = if s >= 256 { 0 } else { s as u8 };
        out.extend_from_slice(&[dim, dim, 0, 0]);
        out.extend_from_slice(&1u16.to_le_bytes()); // planes
        out.extend_from_slice(&32u16.to_le_bytes()); // bits per pixel
        out.extend_from_slice(&(img.len() as u32).to_le_bytes());
        out.extend_from_slice(&offset.to_le_bytes());
        offset += img.len() as u32;
    }
    for img in images {
        out.extend_from_slice(&img);
    }
    out
}

#[allow(dead_code)]
fn bmp_entry(size: u32, px: &[u8]) -> Vec<u8> {
    let mask_row = size.div_ceil(32) * 4;
    let mut out = Vec::new();
    for v in [40u32, size, size * 2] {
        out.extend_from_slice(&v.to_le_bytes());
    }
    out.extend_from_slice(&1u16.to_le_bytes());
    out.extend_from_slice(&32u16.to_le_bytes());
    out.extend_from_slice(&0u32.to_le_bytes()); // BI_RGB
    out.extend_from_slice(&(size * size * 4 + mask_row * size).to_le_bytes());
    out.extend_from_slice(&[0; 16]);
    for y in (0..size as usize).rev() {
        for x in 0..size as usize {
            let i = (y * size as usize + x) * 4;
            out.extend_from_slice(&[px[i + 2], px[i + 1], px[i], px[i + 3]]);
        }
    }
    out.resize(out.len() + (mask_row * size) as usize, 0);
    out
}

/// The icon as a PNG (uncompressed: deflate "stored" blocks), for Windows'
/// toast notifications, which want an image file.
#[allow(dead_code)]
pub fn png_file(size: u32) -> Vec<u8> {
    let px = rgba(size, Badge::None);
    let mut raw = Vec::with_capacity(px.len() + size as usize);
    for row in px.chunks(size as usize * 4) {
        raw.push(0); // filter: none
        raw.extend_from_slice(row);
    }
    let mut zlib = vec![0x78, 0x01];
    let blocks: Vec<&[u8]> = raw.chunks(65_535).collect();
    for (i, block) in blocks.iter().enumerate() {
        zlib.push((i + 1 == blocks.len()) as u8);
        let len = block.len() as u16;
        zlib.extend_from_slice(&len.to_le_bytes());
        zlib.extend_from_slice(&(!len).to_le_bytes());
        zlib.extend_from_slice(block);
    }
    let (mut a, mut b) = (1u32, 0u32);
    for &byte in &raw {
        a = (a + byte as u32) % 65_521;
        b = (b + a) % 65_521;
    }
    zlib.extend_from_slice(&(b << 16 | a).to_be_bytes());

    let mut out = b"\x89PNG\r\n\x1a\n".to_vec();
    let mut ihdr = Vec::new();
    ihdr.extend_from_slice(&size.to_be_bytes());
    ihdr.extend_from_slice(&size.to_be_bytes());
    ihdr.extend_from_slice(&[8, 6, 0, 0, 0]); // 8-bit RGBA
    for (kind, data) in [(b"IHDR", &ihdr[..]), (b"IDAT", &zlib[..]), (b"IEND", &[][..])] {
        out.extend_from_slice(&(data.len() as u32).to_be_bytes());
        let start = out.len();
        out.extend_from_slice(kind);
        out.extend_from_slice(data);
        let crc = crc32(&out[start..]);
        out.extend_from_slice(&crc.to_be_bytes());
    }
    out
}

fn crc32(data: &[u8]) -> u32 {
    let mut crc = !0u32;
    for &byte in data {
        crc ^= byte as u32;
        for _ in 0..8 {
            crc = if crc & 1 != 0 { crc >> 1 ^ 0xEDB8_8320 } else { crc >> 1 };
        }
    }
    !crc
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn png_decodes() {
        let file = png_file(64);
        let decoder = png::Decoder::new(std::io::Cursor::new(file));
        let mut reader = decoder.read_info().unwrap();
        let mut buf = vec![0; reader.output_buffer_size().unwrap()];
        let info = reader.next_frame(&mut buf).unwrap();
        assert_eq!((info.width, info.height, info.color_type), (64, 64, png::ColorType::Rgba));
        assert_eq!(&buf[..info.buffer_size()], &rgba(64, Badge::None)[..]);
    }

    #[test]
    fn corners_transparent_centre_opaque() {
        let n = 32;
        let px = rgba(n, Badge::None);
        assert_eq!(px[3], 0, "top-left corner should be transparent");
        let mid = ((n / 2 * n + n / 2) * 4) as usize;
        assert_eq!(px[mid + 3], 255);
    }

    #[test]
    fn badges_change_the_corner() {
        let n = 32u32;
        let at = |px: &[u8]| {
            let i = ((27 * n + 16) * 4) as usize; // on the badge, off every glyph
            [px[i], px[i + 1], px[i + 2]]
        };
        let ok = at(&rgba(n, Badge::Ok));
        let err = at(&rgba(n, Badge::Error));
        assert!(ok[1] > ok[0] && ok[1] > ok[2], "ok badge should be green: {ok:?}");
        assert!(err[0] > err[1] && err[0] > err[2], "error badge should be red: {err:?}");
        for badge in [Badge::Sending, Badge::Receiving] {
            let c = at(&rgba(n, badge));
            assert!(c[2] > c[1] && c[1] > c[0], "{badge:?} should be blue: {c:?}");
        }
        assert_ne!(rgba(n, Badge::Sending), rgba(n, Badge::Receiving), "the arrows point different ways");
        let off = at(&rgba(n, Badge::Offline));
        assert!(off[0] > off[1] && off[1] > off[2], "offline badge should be orange: {off:?}");
    }

    /// The update dot: the app's orange in the top right corner, a clear ring
    /// around it, and the rest of the icon as it is.
    #[test]
    fn update_dot() {
        for n in [16u32, 24, 32] {
            let (plain, dot) = (rgba(n, Badge::None), rgba(n, Badge::Update));
            let at = |px: &[u8], u: f32, v: f32| {
                let i = (((v * n as f32) as u32 * n + (u * n as f32) as u32) * 4) as usize;
                [px[i], px[i + 1], px[i + 2], px[i + 3]]
            };
            assert_eq!(at(&dot, 0.86, 0.14), [254, 160, 1, 255], "at {n} px");
            if n >= 24 {
                // At 16 px the ring is about a pixel: none of it is wholly clear.
                assert_eq!(at(&dot, 0.86, 0.14 + 0.14 + 0.03)[3], 0, "the ring at {n} px");
            }
            assert_eq!(at(&dot, 0.5, 0.6), at(&plain, 0.5, 0.6));
            assert_eq!(at(&dot, 0.8, 0.8), at(&plain, 0.8, 0.8), "nothing at the bottom right, where the other badges go");
            // About a quarter of the icon wide: its pixels at least half orange, across its middle.
            let row = (0.14 * n as f32) as u32;
            let wide = (0..n).filter(|&x| dot[((row * n + x) * 4) as usize..][..4].starts_with(&[254, 160, 1]) && dot[((row * n + x) * 4 + 3) as usize] >= 128);
            let wide = wide.count() as f32;
            assert!(wide >= 0.2 * n as f32 && wide <= 0.32 * n as f32, "{wide} of {n} px");
        }
    }

    #[test]
    fn setup_icon_is_a_box_with_the_pages() {
        let n = 64u32;
        let px = setup_rgba(n);
        let at = |x: u32, y: u32| {
            let i = ((y * n + x) * 4) as usize;
            [px[i], px[i + 1], px[i + 2], px[i + 3]]
        };
        assert_eq!(at(1, 1)[3], 0, "corners should be transparent");
        assert_eq!(at(40, 10), [254, 226, 123, 255], "the yellow page rises out of the box");
        assert_eq!(at(22, 24), [254, 160, 1, 255], "and the orange one");
        let (left, right, inside) = (at(16, 44), at(48, 44), at(32, 33));
        for (name, c) in [("left face", left), ("right face", right), ("inside", inside)] {
            assert!(c[3] == 255 && c[0] > c[1] && c[1] > c[2], "{name} should be opaque orange-brown: {c:?}");
        }
        let light = |c: [u8; 4]| c[0] as u32 + c[1] as u32 + c[2] as u32;
        assert!(light(right) > light(left) && light(left) > light(inside), "lit from the right, dark inside");
        assert_ne!(px, rgba(n, Badge::None), "it isn't the app's icon");
    }

    #[test]
    fn ico_layout() {
        let ico = ico_file(&[16, 32, 256], |s| rgba(s, Badge::None));
        assert_eq!(&ico[..6], &[0, 0, 1, 0, 3, 0]);
        let first_offset = u32::from_le_bytes(ico[18..22].try_into().unwrap());
        assert_eq!(first_offset, 6 + 16 * 3);
        assert_eq!(ico[6 + 32], 0, "256px entry stores 0 as its width");
        let len16 = u32::from_le_bytes(ico[14..18].try_into().unwrap());
        assert_eq!(len16, 40 + 16 * 16 * 4 + 4 * 16);
    }
}

/// `CCOPY_ICON_OUT=dir cargo test export_icon -- --ignored` writes raw RGBA
/// renders, used to regenerate assets/icon-*.png.
#[cfg(test)]
#[test]
#[ignore]
fn export_icon() {
    let dir = std::path::PathBuf::from(std::env::var("CCOPY_ICON_OUT").expect("set CCOPY_ICON_OUT"));
    for size in [16u32, 20, 24, 32, 64, 256, 512] {
        std::fs::write(dir.join(format!("icon-{size}.rgba")), rgba(size, Badge::None)).unwrap();
    }
    for size in [16u32, 32, 256] {
        std::fs::write(dir.join(format!("setup-{size}.rgba")), setup_rgba(size)).unwrap();
    }
    for (name, badge) in [
        ("ok", Badge::Ok),
        ("error", Badge::Error),
        ("sending", Badge::Sending),
        ("receiving", Badge::Receiving),
        ("offline", Badge::Offline),
        ("update", Badge::Update),
    ] {
        for size in [16u32, 24, 32] {
            std::fs::write(dir.join(format!("badge-{name}-{size}.rgba")), rgba(size, badge)).unwrap();
        }
    }
}
