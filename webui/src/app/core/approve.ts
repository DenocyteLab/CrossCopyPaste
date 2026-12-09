import { toApp } from './device-code';

/** What the QR code on the unlock page holds: the request, and the browser's public key. */
const CODE = /^[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{87}$/;

/** The link in the QR code: opens /approve on the phone, which hands it to the app. */
export function approveLink(id: string, publicKey: string, origin = location.origin): string {
  return `${origin}/approve#${id}.${publicKey}`;
}

/** The link the apps open with (Android and iPhone); null if that isn't a code. */
export function approveAppLink(code: string, userAgent = navigator.userAgent): string | null {
  return CODE.test(code) ? toApp(`unlock#${code}`, userAgent) : null;
}
