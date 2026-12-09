// What every kind of server does the same way, once a browser is signed in:
// adding a device with a setup code, clips both ways, the device list,
// renaming and revoking (docs/protocol.md, Devices and Clips).

import { b64url, check, client, open, seal, setupWrapKey, unwrapKey, wrapKey } from './protocol.mjs';

// browser is signed in to an account whose content key is content (raw
// bytes), on a plan named plan.
export async function devicesAndClips({ url, browser, content, plan }) {
  const setupWrap = await setupWrapKey();
  await browser('POST', '/api/devices', { body: { name: 'No key' }, expect: 400 });
  let r = await browser('POST', '/api/devices', { body: { name: 'E2E device', wrappedKey: await wrapKey(setupWrap, content) }, expect: 201 });
  const { device, token: setupToken } = r.json;
  check(device.pending && setupToken.length === 43, 'a new device gets a setup token');
  await client(url, { token: setupToken })('GET', '/device', { expect: 401 });
  // The claim value: random, the same when the app claims again (docs/protocol.md, Devices).
  const claim = { claim: b64url(globalThis.crypto.getRandomValues(new Uint8Array(32))) };
  await client(url, { token: setupToken })('POST', '/device/claim', { expect: 400 }); // an app too old to send one
  await client(url, { token: setupToken })('POST', '/device/claim', { body: claim, expect: 200 });
  await client(url, { token: setupToken })('POST', '/device/claim', { body: { claim: b64url(new Uint8Array(32)) }, expect: 409 }); // somebody else's
  r = await client(url, { token: setupToken })('POST', '/device/claim', { body: claim, expect: 200 }); // the answer got lost
  const { token } = r.json;
  check(r.json.id === device.id && token.length === 43 && token !== setupToken, "the setup token is swapped for the device's own");
  check(b64url(await unwrapKey(setupWrap, r.json.wrappedKey)) === b64url(content), 'with the content key, which only the setup code opens');
  const app = client(url, { token });

  r = await app('GET', '/device', { expect: 200 });
  await client(url, { token: setupToken })('POST', '/device/claim', { body: claim, expect: 401 }); // a setup code works once
  check(r.json.name === 'E2E device' && r.json.plan === plan && r.json.limits.clipBytes > 0, 'the device can see its name, plan and limits');

  const fromDevice = 'Hello from the device 👋\nline two';
  await app('PUT', '/clip', { body: await seal(content, fromDevice, 'E2E device', 'cli/e2e'), expect: 204 });
  r = await browser('GET', '/api/clip', { expect: 200 });
  let got = await open(content, r.json.clip);
  const seen = await browser('GET', '/api/clip?have=' + r.json.clip.iv, { expect: 200 });
  check(seen.json.unchanged === true && seen.json.clip === undefined, 'a clip the web app has already comes back as unchanged');
  check(got.from === 'E2E device' && got.app === 'cli/e2e' && got.text === fromDevice && r.json.clip.from === undefined, 'the web app decrypts what the device sent, and who sent it');

  const fromWeb = 'Sent from the web app, ünïcödé';
  await browser('PUT', '/api/clip', { body: await seal(content, fromWeb, 'Web browser'), expect: 204 });
  r = await app('GET', '/clip', { expect: 200 });
  got = await open(content, r.json);
  check(got.from === 'Web browser' && got.text === fromWeb && r.json.expiresIn > 0, 'the device decrypts what the web app sent');

  r = await browser('GET', '/api/devices', { expect: 200 });
  const listed = r.json.devices.find((d) => d.id === device.id);
  check(!listed.pending && listed.app === 'cli/e2e' && listed.lastAction === 'received', 'the device list shows it connected, its app and last action');

  await browser('PATCH', `/api/devices/${device.id}`, { body: { name: 'Renamed' }, expect: 200 });
  r = await app('GET', '/device', { expect: 200 });
  check(r.json.name === 'Renamed', 'a rename reaches the device');

  await browser('DELETE', `/api/devices/${device.id}`, { expect: 204 });
  await app('GET', '/clip', { expect: 401 });
  check(true, 'a revoked device is shut out');
}
