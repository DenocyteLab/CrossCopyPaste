/**
 * "Stay signed in on this browser": the content key and the browser's own key
 * pair are kept in IndexedDB as CryptoKey objects, never the secret, the
 * password or the account's sign-in key. The own key's private half can't be
 * read back out; the content key can, because new devices' setup codes need it.
 */
const DB = 'crosscopypaste';
const STORE = 'keys';
const ID = 'current';

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB, 1);
    req.onupgradeneeded = () => req.result.createObjectStore(STORE);
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

async function run<T>(
  mode: IDBTransactionMode,
  op: (s: IDBObjectStore) => IDBRequest<T>,
): Promise<T> {
  const db = await open();
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(STORE, mode);
      const req = op(tx.objectStore(STORE));
      tx.oncomplete = () => resolve(req.result);
      tx.onerror = () => reject(tx.error);
      tx.onabort = () => reject(tx.error);
    });
  } finally {
    db.close();
  }
}

/** Remembered keys, and on the Cloud the account's address (to sign in again). */
export interface StoredKeys {
  content: CryptoKey;
  /** This browser's own key pair (newOwnKey), to sign in again by itself. */
  own: CryptoKeyPair;
  email?: string;
}

export async function loadKeys(): Promise<StoredKeys | null> {
  let k: StoredKeys | undefined;
  try {
    k = await run<StoredKeys | undefined>('readonly', (s) => s.get(ID));
  } catch {
    return null;
  }
  if (k?.content && k.own?.privateKey) return k;
  // Kept the old way, with the account's sign-in key: of no use now.
  if (k) await forgetKeys();
  return null;
}

export async function saveKeys(keys: StoredKeys): Promise<void> {
  const { content, own, email } = keys;
  await run('readwrite', (s) => s.put({ content, own, email }, ID));
}

export async function forgetKeys(): Promise<void> {
  try {
    await run('readwrite', (s) => s.delete(ID));
  } catch {
    // nothing stored, or storage unavailable
  }
}

/**
 * For a passkey that can't unlock by itself: a key this browser keeps, even
 * signed out. The server has the content key wrapped with it, and only hands
 * that out when the passkey signs in. One per passkey, by its credential ID.
 */
export interface BrowserKey {
  /** What this browser calls itself to the server. */
  id: string;
  key: CryptoKey;
}

const browserId = (credentialId: string) => 'browser:' + credentialId;

export async function loadBrowserKey(credentialId: string): Promise<BrowserKey | null> {
  try {
    const b = await run<BrowserKey | undefined>('readonly', (s) => s.get(browserId(credentialId)));
    return b?.id && b.key ? b : null;
  } catch {
    return null;
  }
}

export async function saveBrowserKey(credentialId: string, key: BrowserKey): Promise<void> {
  await run('readwrite', (s) => s.put(key, browserId(credentialId)));
}

export async function forgetBrowserKey(credentialId: string): Promise<void> {
  try {
    await run('readwrite', (s) => s.delete(browserId(credentialId)));
  } catch {
    // nothing stored, or storage unavailable
  }
}
