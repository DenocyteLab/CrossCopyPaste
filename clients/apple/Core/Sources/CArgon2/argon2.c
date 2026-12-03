// Argon2id (RFC 9106, version 0x13), which turns a Cross Copy Paste Cloud
// password into its unlock key (docs/protocol.md). Written from the RFC: the
// BLAKE2b hash (RFC 7693), the variable-length hash H', and the memory-hard
// fill. It's C rather than Swift so it stays quick in unoptimised (Debug)
// builds too. The lanes are filled one after another on one thread, which
// gives the same result as filling them in parallel.

#include "ccopy_argon2.h"

#include <stdlib.h>
#include <string.h>

// ---- BLAKE2b (RFC 7693) ----

static const uint64_t IV[8] = {
    0x6a09e667f3bcc908ULL, 0xbb67ae8584caa73bULL, 0x3c6ef372fe94f82bULL, 0xa54ff53a5f1d36f1ULL,
    0x510e527fade682d1ULL, 0x9b05688c2b3e6c1fULL, 0x1f83d9abfb41bd6bULL, 0x5be0cd19137e2179ULL,
};

static const uint8_t SIGMA[12][16] = {
    {0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
    {14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
    {11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
    {7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
    {9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
    {2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
    {12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
    {13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
    {6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
    {10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
    {0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
    {14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
};

static inline uint64_t rotr(uint64_t x, unsigned n) { return (x >> n) | (x << (64 - n)); }

static inline uint64_t load64(const uint8_t *p) {
    uint64_t v = 0;
    for (int i = 7; i >= 0; i--) v = (v << 8) | p[i];
    return v;
}

static inline void store64(uint8_t *p, uint64_t v) {
    for (int i = 0; i < 8; i++) p[i] = (uint8_t)(v >> (8 * i));
}

static inline void store32(uint8_t *p, uint32_t v) {
    for (int i = 0; i < 4; i++) p[i] = (uint8_t)(v >> (8 * i));
}

typedef struct {
    uint64_t h[8];
    uint64_t t[2];
    uint8_t buf[128];
    size_t buflen;
    size_t outlen;
} blake2b;

static void blake2b_compress(blake2b *s, const uint8_t *block, int last) {
    uint64_t m[16], v[16];
    for (int i = 0; i < 16; i++) m[i] = load64(block + 8 * i);
    for (int i = 0; i < 8; i++) {
        v[i] = s->h[i];
        v[i + 8] = IV[i];
    }
    v[12] ^= s->t[0];
    v[13] ^= s->t[1];
    if (last) v[14] = ~v[14];
#define G(a, b, c, d, x, y)              \
    do {                                 \
        v[a] = v[a] + v[b] + (x);        \
        v[d] = rotr(v[d] ^ v[a], 32);    \
        v[c] = v[c] + v[d];              \
        v[b] = rotr(v[b] ^ v[c], 24);    \
        v[a] = v[a] + v[b] + (y);        \
        v[d] = rotr(v[d] ^ v[a], 16);    \
        v[c] = v[c] + v[d];              \
        v[b] = rotr(v[b] ^ v[c], 63);    \
    } while (0)
    for (int r = 0; r < 12; r++) {
        const uint8_t *z = SIGMA[r];
        G(0, 4, 8, 12, m[z[0]], m[z[1]]);
        G(1, 5, 9, 13, m[z[2]], m[z[3]]);
        G(2, 6, 10, 14, m[z[4]], m[z[5]]);
        G(3, 7, 11, 15, m[z[6]], m[z[7]]);
        G(0, 5, 10, 15, m[z[8]], m[z[9]]);
        G(1, 6, 11, 12, m[z[10]], m[z[11]]);
        G(2, 7, 8, 13, m[z[12]], m[z[13]]);
        G(3, 4, 9, 14, m[z[14]], m[z[15]]);
    }
#undef G
    for (int i = 0; i < 8; i++) s->h[i] ^= v[i] ^ v[i + 8];
}

static void blake2b_init(blake2b *s, size_t outlen) {
    memset(s, 0, sizeof *s);
    memcpy(s->h, IV, sizeof IV);
    s->h[0] ^= 0x01010000ULL ^ (uint64_t)outlen;
    s->outlen = outlen;
}

static void blake2b_update(blake2b *s, const void *in, size_t n) {
    const uint8_t *p = in;
    while (n > 0) {
        // A full buffer is compressed only once more input comes: the last
        // block is compressed in blake2b_final, flagged as last.
        if (s->buflen == 128) {
            s->t[0] += 128;
            if (s->t[0] < 128) s->t[1]++;
            blake2b_compress(s, s->buf, 0);
            s->buflen = 0;
        }
        size_t k = 128 - s->buflen;
        if (k > n) k = n;
        memcpy(s->buf + s->buflen, p, k);
        s->buflen += k;
        p += k;
        n -= k;
    }
}

static void blake2b_final(blake2b *s, uint8_t *out) {
    s->t[0] += s->buflen;
    if (s->t[0] < s->buflen) s->t[1]++;
    memset(s->buf + s->buflen, 0, 128 - s->buflen);
    blake2b_compress(s, s->buf, 1);
    uint8_t full[64];
    for (int i = 0; i < 8; i++) store64(full + 8 * i, s->h[i]);
    memcpy(out, full, s->outlen);
}

static void update32(blake2b *s, uint32_t v) {
    uint8_t b[4];
    store32(b, v);
    blake2b_update(s, b, 4);
}

// H': a hash of any length (RFC 9106, section 3.3).
static void hprime(uint8_t *out, size_t outlen, const uint8_t *in, size_t inlen) {
    blake2b s;
    if (outlen <= 64) {
        blake2b_init(&s, outlen);
        update32(&s, (uint32_t)outlen);
        blake2b_update(&s, in, inlen);
        blake2b_final(&s, out);
        return;
    }
    uint8_t v[64];
    blake2b_init(&s, 64);
    update32(&s, (uint32_t)outlen);
    blake2b_update(&s, in, inlen);
    blake2b_final(&s, v);
    memcpy(out, v, 32);
    out += 32;
    size_t left = outlen - 32;
    while (left > 64) {
        blake2b_init(&s, 64);
        blake2b_update(&s, v, 64);
        blake2b_final(&s, v);
        memcpy(out, v, 32);
        out += 32;
        left -= 32;
    }
    blake2b_init(&s, left);
    blake2b_update(&s, v, 64);
    blake2b_final(&s, out);
}

// ---- The compression function G (RFC 9106, section 3.5) ----

#define BLOCK_WORDS 128

static inline uint64_t fBlaMka(uint64_t x, uint64_t y) {
    return x + y + 2 * ((x & 0xffffffffULL) * (y & 0xffffffffULL));
}

#define GB(a, b, c, d)              \
    do {                            \
        a = fBlaMka(a, b);          \
        d = rotr(d ^ a, 32);        \
        c = fBlaMka(c, d);          \
        b = rotr(b ^ c, 24);        \
        a = fBlaMka(a, b);          \
        d = rotr(d ^ a, 16);        \
        c = fBlaMka(c, d);          \
        b = rotr(b ^ c, 63);        \
    } while (0)

#define ROUND(v0, v1, v2, v3, v4, v5, v6, v7, v8, v9, v10, v11, v12, v13, v14, v15) \
    do {                                                                           \
        GB(v0, v4, v8, v12);                                                       \
        GB(v1, v5, v9, v13);                                                       \
        GB(v2, v6, v10, v14);                                                      \
        GB(v3, v7, v11, v15);                                                      \
        GB(v0, v5, v10, v15);                                                      \
        GB(v1, v6, v11, v12);                                                      \
        GB(v2, v7, v8, v13);                                                       \
        GB(v3, v4, v9, v14);                                                       \
    } while (0)

// next = G(prev, ref), XORed into what next held when with_xor (passes after
// the first). The inputs are read before next is written, so they may alias.
static void fill_block(const uint64_t *prev, const uint64_t *ref, uint64_t *next, int with_xor) {
    uint64_t r[BLOCK_WORDS], tmp[BLOCK_WORDS];
    for (int i = 0; i < BLOCK_WORDS; i++) {
        r[i] = prev[i] ^ ref[i];
        tmp[i] = with_xor ? r[i] ^ next[i] : r[i];
    }
    for (int i = 0; i < 8; i++) {
        uint64_t *v = r + 16 * i;
        ROUND(v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9], v[10], v[11], v[12], v[13], v[14], v[15]);
    }
    for (int i = 0; i < 8; i++) {
        ROUND(r[2 * i], r[2 * i + 1], r[2 * i + 16], r[2 * i + 17], r[2 * i + 32], r[2 * i + 33], r[2 * i + 48], r[2 * i + 49],
              r[2 * i + 64], r[2 * i + 65], r[2 * i + 80], r[2 * i + 81], r[2 * i + 96], r[2 * i + 97], r[2 * i + 112], r[2 * i + 113]);
    }
    for (int i = 0; i < BLOCK_WORDS; i++) next[i] = tmp[i] ^ r[i];
}

// The next 128 pseudo-random values for data-independent addressing.
static void next_addresses(uint64_t *address, uint64_t *input, const uint64_t *zero) {
    input[6]++;
    fill_block(zero, input, address, 0);
    fill_block(zero, address, address, 0);
}

// Which block of the reference lane to use (RFC 9106, section 3.4.1.2).
static uint32_t index_alpha(uint32_t pass, uint32_t slice, uint32_t index, uint32_t segment, uint32_t lane_length,
                            uint32_t j1, int same_lane) {
    uint32_t area;
    if (pass == 0) {
        if (slice == 0) {
            area = index - 1;
        } else if (same_lane) {
            area = slice * segment + index - 1;
        } else {
            area = slice * segment - (index == 0 ? 1 : 0);
        }
    } else if (same_lane) {
        area = lane_length - segment + index - 1;
    } else {
        area = lane_length - segment - (index == 0 ? 1 : 0);
    }
    uint64_t x = j1;
    x = (x * x) >> 32;
    uint64_t relative = (uint64_t)area - 1 - (((uint64_t)area * x) >> 32);
    uint32_t start = 0;
    if (pass != 0) start = (slice == 3) ? 0 : (slice + 1) * segment;
    return (uint32_t)((start + relative) % lane_length);
}

int ccopy_argon2id(const uint8_t *pwd, size_t pwdlen,
                 const uint8_t *salt, size_t saltlen,
                 const uint8_t *secret, size_t secretlen,
                 const uint8_t *ad, size_t adlen,
                 uint32_t t, uint32_t m, uint32_t p,
                 uint8_t *out, size_t outlen) {
    if (p < 1 || p > 0xffffff || t < 1 || m < 8 * p || outlen < 4 || saltlen < 8) return -1;
    const uint32_t lanes = p;
    const uint32_t blocks = 4 * lanes * (m / (4 * lanes));
    const uint32_t lane_length = blocks / lanes;
    const uint32_t segment = lane_length / 4;
    uint64_t *memory = malloc((size_t)blocks * BLOCK_WORDS * sizeof(uint64_t));
    if (!memory) return -2;

    // H0, then the first two blocks of every lane.
    uint8_t h0[72];
    blake2b s;
    blake2b_init(&s, 64);
    update32(&s, lanes);
    update32(&s, (uint32_t)outlen);
    update32(&s, m);
    update32(&s, t);
    update32(&s, 0x13);
    update32(&s, 2); // Argon2id
    update32(&s, (uint32_t)pwdlen);
    blake2b_update(&s, pwd, pwdlen);
    update32(&s, (uint32_t)saltlen);
    blake2b_update(&s, salt, saltlen);
    update32(&s, (uint32_t)secretlen);
    if (secretlen) blake2b_update(&s, secret, secretlen);
    update32(&s, (uint32_t)adlen);
    if (adlen) blake2b_update(&s, ad, adlen);
    blake2b_final(&s, h0);

    uint8_t bytes[1024];
    for (uint32_t lane = 0; lane < lanes; lane++) {
        for (uint32_t k = 0; k < 2; k++) {
            store32(h0 + 64, k);
            store32(h0 + 68, lane);
            hprime(bytes, sizeof bytes, h0, sizeof h0);
            uint64_t *block = memory + ((size_t)lane * lane_length + k) * BLOCK_WORDS;
            for (int i = 0; i < BLOCK_WORDS; i++) block[i] = load64(bytes + 8 * i);
        }
    }

    // The passes, slice by slice (all lanes reach each slice's end together).
    uint64_t zero[BLOCK_WORDS] = {0}, input[BLOCK_WORDS], address[BLOCK_WORDS];
    for (uint32_t pass = 0; pass < t; pass++) {
        for (uint32_t slice = 0; slice < 4; slice++) {
            for (uint32_t lane = 0; lane < lanes; lane++) {
                // Argon2id: the first half of the first pass is data-independent.
                const int independent = pass == 0 && slice < 2;
                if (independent) {
                    memset(input, 0, sizeof input);
                    input[0] = pass;
                    input[1] = lane;
                    input[2] = slice;
                    input[3] = blocks;
                    input[4] = t;
                    input[5] = 2;
                }
                uint32_t first = 0;
                if (pass == 0 && slice == 0) {
                    first = 2;
                    if (independent) next_addresses(address, input, zero);
                }
                size_t curr = (size_t)lane * lane_length + (size_t)slice * segment + first;
                size_t prev = (curr % lane_length == 0) ? curr + lane_length - 1 : curr - 1;
                for (uint32_t i = first; i < segment; i++, curr++, prev++) {
                    if (curr % lane_length == 1) prev = curr - 1;
                    uint64_t random;
                    if (independent) {
                        if (i % BLOCK_WORDS == 0) next_addresses(address, input, zero);
                        random = address[i % BLOCK_WORDS];
                    } else {
                        random = memory[prev * BLOCK_WORDS];
                    }
                    uint32_t ref_lane = (pass == 0 && slice == 0) ? lane : (uint32_t)((random >> 32) % lanes);
                    uint32_t ref_index = index_alpha(pass, slice, i, segment, lane_length, (uint32_t)random, ref_lane == lane);
                    fill_block(memory + prev * BLOCK_WORDS,
                               memory + ((size_t)ref_lane * lane_length + ref_index) * BLOCK_WORDS,
                               memory + curr * BLOCK_WORDS, pass != 0);
                }
            }
        }
    }

    // The tag: H' of the lanes' last blocks XORed together.
    uint64_t final_block[BLOCK_WORDS];
    memcpy(final_block, memory + (size_t)(lane_length - 1) * BLOCK_WORDS, sizeof final_block);
    for (uint32_t lane = 1; lane < lanes; lane++) {
        const uint64_t *last = memory + ((size_t)lane * lane_length + lane_length - 1) * BLOCK_WORDS;
        for (int i = 0; i < BLOCK_WORDS; i++) final_block[i] ^= last[i];
    }
    for (int i = 0; i < BLOCK_WORDS; i++) store64(bytes + 8 * i, final_block[i]);
    hprime(out, outlen, bytes, sizeof bytes);

    // Wipe what the password made, through a volatile pointer so it isn't optimised away.
    volatile uint64_t *wipe = memory;
    for (size_t i = 0; i < (size_t)blocks * BLOCK_WORDS; i++) wipe[i] = 0;
    free(memory);
    volatile uint8_t *wb = bytes;
    for (size_t i = 0; i < sizeof bytes; i++) wb[i] = 0;
    return 0;
}
