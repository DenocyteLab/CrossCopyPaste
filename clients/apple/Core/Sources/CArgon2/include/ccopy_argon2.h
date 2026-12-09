#ifndef CCOPY_ARGON2_H
#define CCOPY_ARGON2_H

#include <stddef.h>
#include <stdint.h>

/// Argon2id, version 0x13 (RFC 9106): the tag of `outlen` bytes for a
/// password and salt (and, optionally, a secret and associated data), with
/// `t` passes over `m` KiB in `p` lanes. 0 on success; -1 for parameters
/// out of range; -2 if the memory couldn't be had.
int ccopy_argon2id(const uint8_t *pwd, size_t pwdlen,
                 const uint8_t *salt, size_t saltlen,
                 const uint8_t *secret, size_t secretlen,
                 const uint8_t *ad, size_t adlen,
                 uint32_t t, uint32_t m, uint32_t p,
                 uint8_t *out, size_t outlen);

#endif
