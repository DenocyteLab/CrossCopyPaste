// Its own module so keys.ts can load it only when needed (Cloud passwords),
// and the bundler keeps just Argon2id from hash-wasm.
export { argon2id } from 'hash-wasm';
