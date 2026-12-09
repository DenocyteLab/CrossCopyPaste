//! Argon2id (RFC 9106, version 0x13), which turns a Cross Copy Paste Cloud
//! password into its unlock key (docs/protocol.md). Written from the RFC, like
//! the Apple apps' (clients/apple/Core/Sources/CArgon2): the BLAKE2b hash
//! (RFC 7693), the variable-length hash H', and the memory-hard fill. The
//! lanes are filled one after another, which gives the same result as filling
//! them in parallel.

const BLOCK_WORDS: usize = 128;

const IV: [u64; 8] = [
    0x6a09e667f3bcc908,
    0xbb67ae8584caa73b,
    0x3c6ef372fe94f82b,
    0xa54ff53a5f1d36f1,
    0x510e527fade682d1,
    0x9b05688c2b3e6c1f,
    0x1f83d9abfb41bd6b,
    0x5be0cd19137e2179,
];

const SIGMA: [[usize; 16]; 12] = [
    [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
    [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
    [11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4],
    [7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8],
    [9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13],
    [2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9],
    [12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11],
    [13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10],
    [6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5],
    [10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0],
    [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
    [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
];

/// BLAKE2b with an output of up to 64 bytes and no key.
struct Blake2b {
    h: [u64; 8],
    t: u128,
    buf: [u8; 128],
    len: usize,
    out: usize,
}

impl Blake2b {
    fn new(out: usize) -> Blake2b {
        let mut h = IV;
        h[0] ^= 0x0101_0000 ^ out as u64;
        Blake2b { h, t: 0, buf: [0; 128], len: 0, out }
    }

    fn compress(&mut self, last: bool) {
        let mut m = [0u64; 16];
        for (i, w) in m.iter_mut().enumerate() {
            *w = u64::from_le_bytes(self.buf[8 * i..8 * i + 8].try_into().unwrap());
        }
        let mut v = [0u64; 16];
        v[..8].copy_from_slice(&self.h);
        v[8..].copy_from_slice(&IV);
        v[12] ^= self.t as u64;
        v[13] ^= (self.t >> 64) as u64;
        if last {
            v[14] = !v[14];
        }
        fn g(v: &mut [u64; 16], a: usize, b: usize, c: usize, d: usize, x: u64, y: u64) {
            v[a] = v[a].wrapping_add(v[b]).wrapping_add(x);
            v[d] = (v[d] ^ v[a]).rotate_right(32);
            v[c] = v[c].wrapping_add(v[d]);
            v[b] = (v[b] ^ v[c]).rotate_right(24);
            v[a] = v[a].wrapping_add(v[b]).wrapping_add(y);
            v[d] = (v[d] ^ v[a]).rotate_right(16);
            v[c] = v[c].wrapping_add(v[d]);
            v[b] = (v[b] ^ v[c]).rotate_right(63);
        }
        for s in &SIGMA {
            g(&mut v, 0, 4, 8, 12, m[s[0]], m[s[1]]);
            g(&mut v, 1, 5, 9, 13, m[s[2]], m[s[3]]);
            g(&mut v, 2, 6, 10, 14, m[s[4]], m[s[5]]);
            g(&mut v, 3, 7, 11, 15, m[s[6]], m[s[7]]);
            g(&mut v, 0, 5, 10, 15, m[s[8]], m[s[9]]);
            g(&mut v, 1, 6, 11, 12, m[s[10]], m[s[11]]);
            g(&mut v, 2, 7, 8, 13, m[s[12]], m[s[13]]);
            g(&mut v, 3, 4, 9, 14, m[s[14]], m[s[15]]);
        }
        for i in 0..8 {
            self.h[i] ^= v[i] ^ v[i + 8];
        }
    }

    fn update(&mut self, mut data: &[u8]) {
        while !data.is_empty() {
            // A full buffer is compressed only once more comes: the last block
            // is compressed in finish, flagged as last.
            if self.len == 128 {
                self.t += 128;
                self.compress(false);
                self.len = 0;
            }
            let n = (128 - self.len).min(data.len());
            self.buf[self.len..self.len + n].copy_from_slice(&data[..n]);
            self.len += n;
            data = &data[n..];
        }
    }

    fn finish(mut self, out: &mut [u8]) {
        self.t += self.len as u128;
        self.buf[self.len..].fill(0);
        self.compress(true);
        let mut full = [0u8; 64];
        for (i, w) in self.h.iter().enumerate() {
            full[8 * i..8 * i + 8].copy_from_slice(&w.to_le_bytes());
        }
        out.copy_from_slice(&full[..self.out]);
    }
}

/// H': a hash of any length (RFC 9106, section 3.3).
fn hprime(out: &mut [u8], input: &[&[u8]]) {
    let len = (out.len() as u32).to_le_bytes();
    if out.len() <= 64 {
        let mut b = Blake2b::new(out.len());
        b.update(&len);
        input.iter().for_each(|p| b.update(p));
        b.finish(out);
        return;
    }
    let mut v = [0u8; 64];
    let mut b = Blake2b::new(64);
    b.update(&len);
    input.iter().for_each(|p| b.update(p));
    b.finish(&mut v);
    out[..32].copy_from_slice(&v[..32]);
    let mut at = 32;
    while out.len() - at > 64 {
        let mut b = Blake2b::new(64);
        b.update(&v);
        b.finish(&mut v);
        out[at..at + 32].copy_from_slice(&v[..32]);
        at += 32;
    }
    let mut b = Blake2b::new(out.len() - at);
    b.update(&v);
    b.finish(&mut out[at..]);
}

#[inline(always)]
fn bla_mka(x: u64, y: u64) -> u64 {
    x.wrapping_add(y).wrapping_add(2u64.wrapping_mul((x & 0xffff_ffff).wrapping_mul(y & 0xffff_ffff)))
}

#[inline(always)]
fn gb(v: &mut [u64; BLOCK_WORDS], a: usize, b: usize, c: usize, d: usize) {
    v[a] = bla_mka(v[a], v[b]);
    v[d] = (v[d] ^ v[a]).rotate_right(32);
    v[c] = bla_mka(v[c], v[d]);
    v[b] = (v[b] ^ v[c]).rotate_right(24);
    v[a] = bla_mka(v[a], v[b]);
    v[d] = (v[d] ^ v[a]).rotate_right(16);
    v[c] = bla_mka(v[c], v[d]);
    v[b] = (v[b] ^ v[c]).rotate_right(63);
}

/// The permutation P on 16 words of the block, given by their indices.
#[inline(always)]
fn round(v: &mut [u64; BLOCK_WORDS], i: [usize; 16]) {
    gb(v, i[0], i[4], i[8], i[12]);
    gb(v, i[1], i[5], i[9], i[13]);
    gb(v, i[2], i[6], i[10], i[14]);
    gb(v, i[3], i[7], i[11], i[15]);
    gb(v, i[0], i[5], i[10], i[15]);
    gb(v, i[1], i[6], i[11], i[12]);
    gb(v, i[2], i[7], i[8], i[13]);
    gb(v, i[3], i[4], i[9], i[14]);
}

/// The compression function G (RFC 9106, section 3.5): G(prev, reference),
/// XORed into what `next` held when `with_xor` (passes after the first).
fn fill_block(prev: &[u64; BLOCK_WORDS], reference: &[u64; BLOCK_WORDS], next: &mut [u64; BLOCK_WORDS], with_xor: bool) {
    let mut r = [0u64; BLOCK_WORDS];
    let mut tmp = [0u64; BLOCK_WORDS];
    for i in 0..BLOCK_WORDS {
        r[i] = prev[i] ^ reference[i];
        tmp[i] = if with_xor { r[i] ^ next[i] } else { r[i] };
    }
    for i in 0..8 {
        let b = 16 * i;
        round(&mut r, [b, b + 1, b + 2, b + 3, b + 4, b + 5, b + 6, b + 7, b + 8, b + 9, b + 10, b + 11, b + 12, b + 13, b + 14, b + 15]);
    }
    for i in 0..8 {
        let c = 2 * i;
        round(&mut r, [c, c + 1, c + 16, c + 17, c + 32, c + 33, c + 48, c + 49, c + 64, c + 65, c + 80, c + 81, c + 96, c + 97, c + 112, c + 113]);
    }
    for i in 0..BLOCK_WORDS {
        next[i] = tmp[i] ^ r[i];
    }
}

/// The next 128 pseudo-random values for data-independent addressing.
fn next_addresses(address: &mut [u64; BLOCK_WORDS], input: &mut [u64; BLOCK_WORDS]) {
    let zero = [0u64; BLOCK_WORDS];
    input[6] += 1;
    fill_block(&zero, input, address, false);
    let first = *address;
    fill_block(&zero, &first, address, false);
}

/// Which block of the reference lane to use (RFC 9106, section 3.4.1.2).
fn index_alpha(pass: u32, slice: u32, index: u32, segment: u32, lane_length: u32, j1: u32, same_lane: bool) -> u32 {
    let area: u32 = if pass == 0 {
        if slice == 0 {
            index - 1
        } else if same_lane {
            slice * segment + index - 1
        } else {
            slice * segment - u32::from(index == 0)
        }
    } else if same_lane {
        lane_length - segment + index - 1
    } else {
        lane_length - segment - u32::from(index == 0)
    };
    let area = area as u64;
    let x = (j1 as u64 * j1 as u64) >> 32;
    let relative = area - 1 - ((area * x) >> 32);
    let start: u32 = if pass != 0 && slice != 3 { (slice + 1) * segment } else { 0 };
    let start = start as u64;
    ((start + relative) % lane_length as u64) as u32
}

/// Argon2id's tag of `out.len()` bytes for a password and salt (and, for the
/// RFC's test vector, a secret and associated data), with `t` passes over
/// `m` KiB in `p` lanes. None for parameters out of range.
#[allow(clippy::too_many_arguments)]
pub fn argon2id(password: &[u8], salt: &[u8], secret: &[u8], ad: &[u8], t: u32, m: u32, p: u32, out: &mut [u8]) -> Option<()> {
    if p < 1 || t < 1 || m < 8 * p || out.len() < 4 || salt.len() < 8 {
        return None;
    }
    let lanes = p;
    let blocks = 4 * lanes * (m / (4 * lanes));
    let lane_length = blocks / lanes;
    let segment = lane_length / 4;
    let mut memory = vec![[0u64; BLOCK_WORDS]; blocks as usize];

    // H0, then the first two blocks of every lane.
    let mut h0 = [0u8; 72];
    let mut b = Blake2b::new(64);
    for v in [lanes, out.len() as u32, m, t, 0x13, 2] {
        b.update(&v.to_le_bytes());
    }
    for part in [password, salt, secret, ad] {
        b.update(&(part.len() as u32).to_le_bytes());
        b.update(part);
    }
    b.finish(&mut h0[..64]);
    let mut bytes = [0u8; 1024];
    for lane in 0..lanes {
        for k in 0..2u32 {
            h0[64..68].copy_from_slice(&k.to_le_bytes());
            h0[68..72].copy_from_slice(&lane.to_le_bytes());
            hprime(&mut bytes, &[&h0]);
            let block = &mut memory[(lane * lane_length + k) as usize];
            for (i, w) in block.iter_mut().enumerate() {
                *w = u64::from_le_bytes(bytes[8 * i..8 * i + 8].try_into().unwrap());
            }
        }
    }

    // The passes, slice by slice (all lanes reach each slice's end together).
    let mut input = [0u64; BLOCK_WORDS];
    let mut address = [0u64; BLOCK_WORDS];
    for pass in 0..t {
        for slice in 0..4 {
            for lane in 0..lanes {
                // Argon2id: the first half of the first pass is data-independent.
                let independent = pass == 0 && slice < 2;
                if independent {
                    input = [0u64; BLOCK_WORDS];
                    input[..6].copy_from_slice(&[pass as u64, lane as u64, slice as u64, blocks as u64, t as u64, 2]);
                }
                let mut first = 0;
                if pass == 0 && slice == 0 {
                    first = 2;
                    if independent {
                        next_addresses(&mut address, &mut input);
                    }
                }
                let mut curr = (lane * lane_length + slice * segment + first) as usize;
                let mut prev = if curr % lane_length as usize == 0 { curr + lane_length as usize - 1 } else { curr - 1 };
                for i in first..segment {
                    if curr % lane_length as usize == 1 {
                        prev = curr - 1;
                    }
                    let random = if independent {
                        if i as usize % BLOCK_WORDS == 0 {
                            next_addresses(&mut address, &mut input);
                        }
                        address[i as usize % BLOCK_WORDS]
                    } else {
                        memory[prev][0]
                    };
                    let ref_lane = if pass == 0 && slice == 0 { lane } else { ((random >> 32) % lanes as u64) as u32 };
                    let ref_index = index_alpha(pass, slice, i, segment, lane_length, random as u32, ref_lane == lane);
                    let reference = memory[(ref_lane * lane_length + ref_index) as usize];
                    let previous = memory[prev];
                    fill_block(&previous, &reference, &mut memory[curr], pass != 0);
                    curr += 1;
                    prev += 1;
                }
            }
        }
    }

    // The tag: H' of the lanes' last blocks XORed together.
    let mut last = memory[(lane_length - 1) as usize];
    for lane in 1..lanes {
        let block = &memory[(lane * lane_length + lane_length - 1) as usize];
        for i in 0..BLOCK_WORDS {
            last[i] ^= block[i];
        }
    }
    for (i, w) in last.iter().enumerate() {
        bytes[8 * i..8 * i + 8].copy_from_slice(&w.to_le_bytes());
    }
    hprime(out, &[&bytes]);
    // What the password made goes as it came.
    memory.iter_mut().for_each(|b| b.fill(0));
    bytes.fill(0);
    Some(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn hex(b: &[u8]) -> String {
        b.iter().map(|x| format!("{x:02x}")).collect()
    }

    #[test]
    fn matches_rfc_9106() {
        let mut out = [0u8; 32];
        argon2id(&[1; 32], &[2; 16], &[3; 8], &[4; 12], 3, 32, 4, &mut out).unwrap();
        assert_eq!(hex(&out), "0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659");
    }

    #[test]
    fn refuses_parameters_out_of_range() {
        let mut out = [0u8; 32];
        assert!(argon2id(b"pw", &[2; 16], &[], &[], 0, 64, 4, &mut out).is_none());
        assert!(argon2id(b"pw", &[2; 16], &[], &[], 3, 16, 4, &mut out).is_none());
        assert!(argon2id(b"pw", &[2; 4], &[], &[], 3, 64, 4, &mut out).is_none());
    }
}
