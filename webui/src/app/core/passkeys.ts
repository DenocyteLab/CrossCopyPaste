import { Bytes, fromBase64Url, toBase64Url } from './bytes';
import { PASSKEY_PRF_INPUT } from './keys';

/**
 * The browser's side of passkeys (WebAuthn), for Cross Copy Paste Cloud.
 * The server sends options in WebAuthn's JSON form; what goes back is a
 * RegistrationResponseJSON or AuthenticationResponseJSON built here by hand,
 * so the PRF output (which unlocks the content key) is never in it.
 */

/** Options as the server sends them (binary values in base64url). */
type JsonOptions = Record<string, unknown>;

interface JsonDescriptor {
  type: string;
  id: string;
  transports?: string[];
}

/** Whether this browser can use passkeys at all. */
export function passkeysSupported(): boolean {
  return (
    typeof window !== 'undefined' && 'PublicKeyCredential' in window && !!navigator.credentials
  );
}

/** Whether passkeys can be offered in the email field's autofill. */
export async function autofillSupported(): Promise<boolean> {
  if (!passkeysSupported()) return false;
  const pkc = PublicKeyCredential as unknown as {
    isConditionalMediationAvailable?: () => Promise<boolean>;
  };
  try {
    return (await pkc.isConditionalMediationAvailable?.()) ?? false;
  } catch {
    return false;
  }
}

export class PasskeyError extends Error {}

/** Someone closed the passkey prompt, or let it time out: nothing to say. */
export class PasskeyCancelled extends Error {}

function descriptors(list: unknown): PublicKeyCredentialDescriptor[] {
  return ((list as JsonDescriptor[] | undefined) ?? []).map((d) => ({
    type: 'public-key',
    id: fromBase64Url(d.id),
    transports: d.transports as AuthenticatorTransport[] | undefined,
  }));
}

function creationOptions(o: JsonOptions): PublicKeyCredentialCreationOptions {
  const user = o['user'] as { id: string; name: string; displayName: string };
  return {
    rp: o['rp'] as PublicKeyCredentialRpEntity,
    user: { id: fromBase64Url(user.id), name: user.name, displayName: user.displayName },
    challenge: fromBase64Url(o['challenge'] as string),
    pubKeyCredParams: o['pubKeyCredParams'] as PublicKeyCredentialParameters[],
    timeout: o['timeout'] as number,
    excludeCredentials: descriptors(o['excludeCredentials']),
    authenticatorSelection: o['authenticatorSelection'] as AuthenticatorSelectionCriteria,
    attestation: 'none',
    extensions: {
      prf: { eval: { first: PASSKEY_PRF_INPUT } },
    } as AuthenticationExtensionsClientInputs,
  };
}

function requestOptions(o: JsonOptions): PublicKeyCredentialRequestOptions {
  return {
    challenge: fromBase64Url(o['challenge'] as string),
    rpId: o['rpId'] as string,
    timeout: o['timeout'] as number,
    userVerification: 'required',
    allowCredentials: descriptors(o['allowCredentials']),
    extensions: {
      prf: { eval: { first: PASSKEY_PRF_INPUT } },
    } as AuthenticationExtensionsClientInputs,
  };
}

function b64(buf: ArrayBuffer | null | undefined): string | undefined {
  return buf ? toBase64Url(new Uint8Array(buf)) : undefined;
}

interface PrfOutput {
  enabled?: boolean;
  results?: { first?: BufferSource };
}

function prfOf(cred: PublicKeyCredential): { enabled: boolean; output?: Bytes } {
  const prf = (cred.getClientExtensionResults() as { prf?: PrfOutput }).prf;
  const first = prf?.results?.first;
  if (!first) return { enabled: !!prf?.enabled };
  const view =
    first instanceof ArrayBuffer
      ? new Uint8Array(first)
      : new Uint8Array(first.buffer, first.byteOffset, first.byteLength);
  return { enabled: true, output: new Uint8Array(view) as Bytes };
}

function failed(e: unknown): Error {
  if (e instanceof DOMException) {
    switch (e.name) {
      case 'NotAllowedError':
      case 'AbortError':
        return new PasskeyCancelled();
      case 'InvalidStateError':
        return new PasskeyError('That passkey is already on your account.');
      case 'SecurityError':
        return new PasskeyError('Passkeys can’t be used on this address.');
      case 'NotSupportedError':
        return new PasskeyError(
          'This browser or device can’t use passkeys here. Try a password manager, or another device.',
        );
    }
  }
  return new PasskeyError('The passkey didn’t work. Try again.');
}

/** A new passkey: what to send the server, and its PRF output if it has PRF. */
export interface NewPasskey {
  credential: Record<string, unknown>;
  prf?: Bytes;
}

/** Makes a passkey from the server's creation options, asking for PRF. */
export async function createPasskey(options: JsonOptions): Promise<NewPasskey> {
  let cred: PublicKeyCredential;
  try {
    cred = (await navigator.credentials.create({
      publicKey: creationOptions(options),
    })) as PublicKeyCredential;
  } catch (e) {
    throw failed(e);
  }
  if (!cred) throw new PasskeyCancelled();
  const r = cred.response as AuthenticatorAttestationResponse;
  const credential = {
    id: cred.id,
    rawId: b64(cred.rawId),
    type: 'public-key',
    authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    response: {
      clientDataJSON: b64(r.clientDataJSON),
      attestationObject: b64(r.attestationObject),
      transports: r.getTransports?.() ?? [],
    },
  };
  let { enabled, output } = prfOf(cred);
  // Some authenticators only evaluate PRF when signing: ask the new passkey
  // once, with a challenge of our own (the server never sees this answer).
  if (enabled && !output) {
    try {
      const again = (await navigator.credentials.get({
        publicKey: {
          challenge: crypto.getRandomValues(new Uint8Array(32)),
          rpId: (options['rp'] as { id: string }).id,
          allowCredentials: [{ type: 'public-key', id: cred.rawId }],
          userVerification: 'required',
          extensions: {
            prf: { eval: { first: PASSKEY_PRF_INPUT } },
          } as AuthenticationExtensionsClientInputs,
        },
      })) as PublicKeyCredential | null;
      if (again) output = prfOf(again).output;
    } catch {
      // Then it signs in, but the password unlocks.
    }
  }
  return { credential, prf: output };
}

/** A passkey's answer: what to send the server, and its PRF output if it has PRF. */
export interface PasskeyAnswer {
  credential: Record<string, unknown>;
  prf?: Bytes;
}

/**
 * Asks for a passkey with the server's request options. conditional offers
 * the passkeys in the email field's autofill instead of a prompt, until
 * signal aborts it.
 */
export async function usePasskey(
  options: JsonOptions,
  conditional?: AbortSignal,
): Promise<PasskeyAnswer> {
  let cred: PublicKeyCredential;
  try {
    cred = (await navigator.credentials.get({
      publicKey: requestOptions(options),
      ...(conditional
        ? { mediation: 'conditional' as CredentialMediationRequirement, signal: conditional }
        : {}),
    })) as PublicKeyCredential;
  } catch (e) {
    // Nobody asked for the autofill's offer, so it fails quietly.
    if (conditional) throw new PasskeyCancelled();
    throw failed(e);
  }
  if (!cred) throw new PasskeyCancelled();
  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    credential: {
      id: cred.id,
      rawId: b64(cred.rawId),
      type: 'public-key',
      authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
      response: {
        clientDataJSON: b64(r.clientDataJSON),
        authenticatorData: b64(r.authenticatorData),
        signature: b64(r.signature),
        userHandle: b64(r.userHandle),
      },
    },
    prf: prfOf(cred).output,
  };
}

type Signals = {
  signalAllAcceptedCredentials?: (o: {
    rpId: string;
    userId: string;
    allAcceptedCredentialIds: string[];
  }) => Promise<void>;
  signalUnknownCredential?: (o: { rpId: string; credentialId: string }) => Promise<void>;
};

/**
 * Tells the password manager which of this account's passkeys still work,
 * so it can tidy away removed ones (where the browser supports it).
 */
export function signalAccepted(rpId: string, userId: string, credentialIds: string[]): void {
  const pkc = (window as { PublicKeyCredential?: Signals }).PublicKeyCredential;
  void pkc
    ?.signalAllAcceptedCredentials?.({ rpId, userId, allAcceptedCredentialIds: credentialIds })
    .catch(() => {});
}

/** Tells the password manager a passkey no longer works here. */
export function signalUnknown(rpId: string, credentialId: string): void {
  const pkc = (window as { PublicKeyCredential?: Signals }).PublicKeyCredential;
  void pkc?.signalUnknownCredential?.({ rpId, credentialId }).catch(() => {});
}
