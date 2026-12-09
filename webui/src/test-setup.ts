// Unit tests run in jsdom. Make sure Web Crypto is the real one, from Node.
const node = (globalThis as { process?: { getBuiltinModule?: (id: string) => { webcrypto?: Crypto } } }).process;
const webcrypto = node?.getBuiltinModule?.('node:crypto')?.webcrypto;
if (!globalThis.crypto?.subtle && webcrypto) {
  Object.defineProperty(globalThis, 'crypto', { value: webcrypto, configurable: true });
}
