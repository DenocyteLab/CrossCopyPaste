//! Passkeys with Windows' own window (webauthn.dll): Windows Hello, a phone,
//! or a security key. Signing in or confirming with one (`get`), and making
//! one for the Account page (`create`). It's loaded when needed, so the app
//! still starts on a Windows without it.
//!
//! The passkey is asked for the PRF extension (docs/protocol.md, Passkeys);
//! webauthn.dll turns the PRF input into the authenticator's hmac-secret salt
//! itself, as browsers do, so a passkey made in a browser unlocks here too.

use crate::account::{NewPasskey, PasskeyCreation};
use crate::cloud::{PASSKEY_PRF_INPUT, PasskeyAnswer, PasskeyRequest};
use super::util::wide;
use ring::rand::{SecureRandom, SystemRandom};
use std::ptr::{null, null_mut};
use std::sync::OnceLock;
use windows_sys::Win32::Foundation::HWND;
use windows_sys::Win32::Networking::WindowsWebServices::{
    WEBAUTHN_API_VERSION_4, WEBAUTHN_API_VERSION_6, WEBAUTHN_API_VERSION_7, WEBAUTHN_ASSERTION, WEBAUTHN_ATTESTATION_CONVEYANCE_PREFERENCE_NONE,
    WEBAUTHN_AUTHENTICATOR_ATTACHMENT_ANY, WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS, WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_6,
    WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_7, WEBAUTHN_AUTHENTICATOR_HMAC_SECRET_VALUES_FLAG, WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS,
    WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_5, WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_6,
    WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_7, WEBAUTHN_CLIENT_DATA, WEBAUTHN_CLIENT_DATA_CURRENT_VERSION, WEBAUTHN_COSE_CREDENTIAL_PARAMETER,
    WEBAUTHN_COSE_CREDENTIAL_PARAMETER_CURRENT_VERSION, WEBAUTHN_COSE_CREDENTIAL_PARAMETERS, WEBAUTHN_CREDENTIAL_ATTESTATION,
    WEBAUTHN_CREDENTIAL_ATTESTATION_VERSION_2, WEBAUTHN_CREDENTIAL_ATTESTATION_VERSION_3, WEBAUTHN_CREDENTIAL_ATTESTATION_VERSION_5, WEBAUTHN_CREDENTIAL_EX,
    WEBAUTHN_CREDENTIAL_EX_CURRENT_VERSION, WEBAUTHN_CREDENTIAL_LIST, WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY, WEBAUTHN_CREDENTIALS, WEBAUTHN_CTAP_TRANSPORT_BLE,
    WEBAUTHN_CTAP_TRANSPORT_HYBRID, WEBAUTHN_CTAP_TRANSPORT_INTERNAL, WEBAUTHN_CTAP_TRANSPORT_NFC, WEBAUTHN_CTAP_TRANSPORT_USB,
    WEBAUTHN_ENTERPRISE_ATTESTATION_NONE, WEBAUTHN_EXTENSION, WEBAUTHN_EXTENSIONS, WEBAUTHN_EXTENSIONS_IDENTIFIER_HMAC_SECRET, WEBAUTHN_HASH_ALGORITHM_SHA_256,
    WEBAUTHN_HMAC_SECRET_SALT, WEBAUTHN_HMAC_SECRET_SALT_VALUES, WEBAUTHN_LARGE_BLOB_SUPPORT_NONE, WEBAUTHN_RP_ENTITY_INFORMATION,
    WEBAUTHN_RP_ENTITY_INFORMATION_CURRENT_VERSION, WEBAUTHN_USER_ENTITY_INFORMATION, WEBAUTHN_USER_ENTITY_INFORMATION_CURRENT_VERSION,
    WEBAUTHN_USER_VERIFICATION_REQUIREMENT_REQUIRED,
};
use windows_sys::Win32::System::LibraryLoader::{GetProcAddress, LOAD_LIBRARY_SEARCH_SYSTEM32, LoadLibraryExW};
use windows_sys::core::{BOOL, HRESULT, PCWSTR};

/// API version 8 (webauthn.h): a new passkey's PRF output can come back at
/// once (make-credential options 8, attestation 7). windows-sys stops at the
/// versions before, so the newer fields are declared here; each version's
/// structure is the one before with fields added at the end.
const API_VERSION_8: u32 = 8;
const MAKE_CREDENTIAL_OPTIONS_VERSION_8: u32 = 8;
const CREDENTIAL_ATTESTATION_VERSION_7: u32 = 7;

#[repr(C)]
struct MakeCredentialOptions8 {
    v7: WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS,
    /// PRF inputs to evaluate as the passkey is made (pPRFGlobalEval).
    prf_global_eval: *mut WEBAUTHN_HMAC_SECRET_SALT,
    credential_hints: u32,
    credential_hint_list: *mut PCWSTR,
    third_party_payment: BOOL,
}

#[repr(C)]
struct Attestation7 {
    v6: WEBAUTHN_CREDENTIAL_ATTESTATION,
    /// The PRF output (pHmacSecret).
    hmac_secret: *mut WEBAUTHN_HMAC_SECRET_SALT,
    third_party_payment: BOOL,
}

// Each adds its fields after the version before's, which ends with a pointer:
// no padding comes between.
#[cfg(target_pointer_width = "64")]
const _: () = assert!(
    size_of::<MakeCredentialOptions8>() == size_of::<WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS>() + 32
        && size_of::<Attestation7>() == size_of::<WEBAUTHN_CREDENTIAL_ATTESTATION>() + 16
        && std::mem::offset_of!(MakeCredentialOptions8, prf_global_eval) == size_of::<WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS>()
        && std::mem::offset_of!(Attestation7, hmac_secret) == size_of::<WEBAUTHN_CREDENTIAL_ATTESTATION>()
);

type GetApiVersion = unsafe extern "system" fn() -> u32;
type GetAssertion = unsafe extern "system" fn(
    HWND,
    PCWSTR,
    *const WEBAUTHN_CLIENT_DATA,
    *const WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS,
    *mut *mut WEBAUTHN_ASSERTION,
) -> HRESULT;
type FreeAssertion = unsafe extern "system" fn(*const WEBAUTHN_ASSERTION);
type MakeCredential = unsafe extern "system" fn(
    HWND,
    *const WEBAUTHN_RP_ENTITY_INFORMATION,
    *const WEBAUTHN_USER_ENTITY_INFORMATION,
    *const WEBAUTHN_COSE_CREDENTIAL_PARAMETERS,
    *const WEBAUTHN_CLIENT_DATA,
    *const WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS,
    *mut *mut WEBAUTHN_CREDENTIAL_ATTESTATION,
) -> HRESULT;
type FreeAttestation = unsafe extern "system" fn(*const WEBAUTHN_CREDENTIAL_ATTESTATION);

struct Api {
    version: u32,
    get_assertion: GetAssertion,
    free_assertion: FreeAssertion,
    make_credential: MakeCredential,
    free_attestation: FreeAttestation,
}

/// webauthn.dll's functions, if this Windows has them.
fn api() -> Option<&'static Api> {
    static API: OnceLock<Option<Api>> = OnceLock::new();
    API.get_or_init(|| unsafe {
        let lib = LoadLibraryExW(wide("webauthn.dll").as_ptr(), null_mut(), LOAD_LIBRARY_SEARCH_SYSTEM32);
        if lib.is_null() {
            return None;
        }
        let version: GetApiVersion = std::mem::transmute(GetProcAddress(lib, c"WebAuthNGetApiVersionNumber".as_ptr().cast())?);
        let get_assertion: GetAssertion = std::mem::transmute(GetProcAddress(lib, c"WebAuthNAuthenticatorGetAssertion".as_ptr().cast())?);
        let free_assertion: FreeAssertion = std::mem::transmute(GetProcAddress(lib, c"WebAuthNFreeAssertion".as_ptr().cast())?);
        let make_credential: MakeCredential = std::mem::transmute(GetProcAddress(lib, c"WebAuthNAuthenticatorMakeCredential".as_ptr().cast())?);
        let free_attestation: FreeAttestation = std::mem::transmute(GetProcAddress(lib, c"WebAuthNFreeCredentialAttestation".as_ptr().cast())?);
        Some(Api { version: version(), get_assertion, free_assertion, make_credential, free_attestation })
    })
    .as_ref()
}

/// Whether this Windows can sign in with a passkey that unlocks, and make
/// one: version 4 of the API brought PRF (Windows 11, and recent Windows 10).
pub fn available() -> bool {
    api().is_some_and(|a| a.version >= WEBAUTHN_API_VERSION_4)
}

/// Why no passkey came back.
pub enum Failure {
    /// The window was closed, or timed out: nothing to say.
    Cancelled,
    /// None of the passkeys asked for is on this PC, or on what was chosen.
    NotFound,
    Failed(String),
}

// HRESULTs webauthn.dll answers with when the person backs out.
const NTE_USER_CANCELLED: HRESULT = 0x8009_0036_u32 as HRESULT;
const HRESULT_CANCELLED: HRESULT = 0x8007_04C7_u32 as HRESULT; // ERROR_CANCELLED
const NTE_NOT_FOUND: HRESULT = 0x8009_0011_u32 as HRESULT;
// The authenticator has one of the passkeys it was told to leave out.
const NTE_EXISTS: HRESULT = 0x8009_000F_u32 as HRESULT;

fn too_old() -> Failure {
    Failure::Failed("This version of Windows can’t use passkeys here. Update Windows, or use your password.".into())
}

/// Makes a passkey for `c`, as a browser at `origin` would: discoverable,
/// with user verification, asking for PRF. Windows' window belongs to `owner`.
pub fn create(owner: HWND, c: &PasskeyCreation, origin: &str) -> Result<NewPasskey, Failure> {
    let api = api().filter(|a| a.version >= WEBAUTHN_API_VERSION_4).ok_or_else(too_old)?;
    let (rp_id, rp_name) = (wide(&c.rp_id), wide(&c.rp_name));
    let rp = WEBAUTHN_RP_ENTITY_INFORMATION {
        dwVersion: WEBAUTHN_RP_ENTITY_INFORMATION_CURRENT_VERSION,
        pwszId: rp_id.as_ptr(),
        pwszName: rp_name.as_ptr(),
        pwszIcon: null(),
    };
    let mut user_id = c.user_id.clone();
    let (user_name, display_name) = (wide(&c.user_name), wide(&c.user_display_name));
    let user = WEBAUTHN_USER_ENTITY_INFORMATION {
        dwVersion: WEBAUTHN_USER_ENTITY_INFORMATION_CURRENT_VERSION,
        cbId: user_id.len() as u32,
        pbId: user_id.as_mut_ptr(),
        pwszName: user_name.as_ptr(),
        pwszIcon: null(),
        pwszDisplayName: display_name.as_ptr(),
    };
    let mut params: Vec<WEBAUTHN_COSE_CREDENTIAL_PARAMETER> = c
        .algorithms
        .iter()
        .map(|&alg| WEBAUTHN_COSE_CREDENTIAL_PARAMETER {
            dwVersion: WEBAUTHN_COSE_CREDENTIAL_PARAMETER_CURRENT_VERSION,
            pwszCredentialType: WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY,
            lAlg: alg,
        })
        .collect();
    let cose = WEBAUTHN_COSE_CREDENTIAL_PARAMETERS { cCredentialParameters: params.len() as u32, pCredentialParameters: params.as_mut_ptr() };
    let mut client_data_json = c.client_data(origin);
    let client_data = WEBAUTHN_CLIENT_DATA {
        dwVersion: WEBAUTHN_CLIENT_DATA_CURRENT_VERSION,
        cbClientDataJSON: client_data_json.len() as u32,
        pbClientDataJSON: client_data_json.as_mut_ptr(),
        pwszHashAlgId: WEBAUTHN_HASH_ALGORITHM_SHA_256,
    };
    // The account's passkeys: the same authenticator isn't added twice.
    let mut ids: Vec<Vec<u8>> = c.exclude.clone();
    let mut creds = credentials(&mut ids);
    let mut cred_ptrs: Vec<*mut WEBAUTHN_CREDENTIAL_EX> = creds.iter_mut().map(|c| c as *mut _).collect();
    let mut exclude = WEBAUTHN_CREDENTIAL_LIST { cCredentials: cred_ptrs.len() as u32, ppCredentials: cred_ptrs.as_mut_ptr() };

    // PRF, in the way this Windows knows: API version 8 evaluates it at once
    // (the salt WebAuthn makes from the input, given as it is, so Windows
    // Hello also says it has PRF); 6 and 7 have a switch; 4 and 5 take the
    // hmac-secret extension.
    let version = match api.version {
        API_VERSION_8.. => MAKE_CREDENTIAL_OPTIONS_VERSION_8,
        WEBAUTHN_API_VERSION_7 => WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_7,
        WEBAUTHN_API_VERSION_6 => WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_6,
        _ => WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_5,
    };
    let mut salt = crate::cloud::prf_salt(PASSKEY_PRF_INPUT);
    let mut prf_eval = WEBAUTHN_HMAC_SECRET_SALT { cbFirst: salt.len() as u32, pbFirst: salt.as_mut_ptr(), cbSecond: 0, pbSecond: null_mut() };
    let mut hmac_secret: BOOL = 1;
    let mut extension = WEBAUTHN_EXTENSION {
        pwszExtensionIdentifier: WEBAUTHN_EXTENSIONS_IDENTIFIER_HMAC_SECRET,
        cbExtension: std::mem::size_of::<BOOL>() as u32,
        pvExtension: (&mut hmac_secret as *mut BOOL).cast(),
    };
    let by_extension = version < WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_6;
    let options = MakeCredentialOptions8 {
        v7: WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS {
            dwVersion: version,
            dwTimeoutMilliseconds: c.timeout_ms,
            CredentialList: WEBAUTHN_CREDENTIALS { cCredentials: 0, pCredentials: null_mut() },
            Extensions: if by_extension {
                WEBAUTHN_EXTENSIONS { cExtensions: 1, pExtensions: &mut extension }
            } else {
                WEBAUTHN_EXTENSIONS { cExtensions: 0, pExtensions: null_mut() }
            },
            dwAuthenticatorAttachment: WEBAUTHN_AUTHENTICATOR_ATTACHMENT_ANY,
            bRequireResidentKey: 1,
            dwUserVerificationRequirement: WEBAUTHN_USER_VERIFICATION_REQUIREMENT_REQUIRED,
            dwAttestationConveyancePreference: WEBAUTHN_ATTESTATION_CONVEYANCE_PREFERENCE_NONE,
            // The salt is WebAuthn's already (cloud::prf_salt).
            dwFlags: if version >= MAKE_CREDENTIAL_OPTIONS_VERSION_8 { WEBAUTHN_AUTHENTICATOR_HMAC_SECRET_VALUES_FLAG } else { 0 },
            pCancellationId: null_mut(),
            pExcludeCredentialList: if cred_ptrs.is_empty() { null_mut() } else { &mut exclude },
            dwEnterpriseAttestation: WEBAUTHN_ENTERPRISE_ATTESTATION_NONE,
            dwLargeBlobSupport: WEBAUTHN_LARGE_BLOB_SUPPORT_NONE,
            bPreferResidentKey: 1,
            bBrowserInPrivateMode: 0,
            bEnablePrf: if by_extension { 0 } else { 1 },
            pLinkedDevice: null_mut(),
            cbJsonExt: 0,
            pbJsonExt: null_mut(),
        },
        prf_global_eval: if version >= MAKE_CREDENTIAL_OPTIONS_VERSION_8 { &mut prf_eval } else { null_mut() },
        credential_hints: 0,
        credential_hint_list: null_mut(),
        third_party_payment: 0,
    };

    let mut made: *mut WEBAUTHN_CREDENTIAL_ATTESTATION = null_mut();
    let hr = unsafe { (api.make_credential)(owner, &rp, &user, &cose, &client_data, &options.v7, &mut made) };
    if hr != 0 || made.is_null() {
        return Err(match hr {
            NTE_USER_CANCELLED | HRESULT_CANCELLED => Failure::Cancelled,
            NTE_EXISTS => Failure::Failed("That passkey is already on your account.".into()),
            _ => Failure::Failed(format!("Windows couldn’t make the passkey (error 0x{:08X}). Try again.", hr as u32)),
        });
    }
    let passkey = unsafe {
        let a = &*made;
        let transport = if a.dwVersion >= WEBAUTHN_CREDENTIAL_ATTESTATION_VERSION_3 {
            match a.dwUsedTransport {
                WEBAUTHN_CTAP_TRANSPORT_INTERNAL => "internal",
                WEBAUTHN_CTAP_TRANSPORT_USB => "usb",
                WEBAUTHN_CTAP_TRANSPORT_NFC => "nfc",
                WEBAUTHN_CTAP_TRANSPORT_BLE => "ble",
                WEBAUTHN_CTAP_TRANSPORT_HYBRID => "hybrid",
                _ => "",
            }
        } else {
            ""
        };
        let prf_enabled = if by_extension {
            // The extension's answer: hmac-secret, TRUE.
            a.dwVersion >= WEBAUTHN_CREDENTIAL_ATTESTATION_VERSION_2
                && (0..a.Extensions.cExtensions as usize).any(|i| {
                    let e = &*a.Extensions.pExtensions.add(i);
                    wide_eq(e.pwszExtensionIdentifier, "hmac-secret")
                        && e.cbExtension as usize >= std::mem::size_of::<BOOL>()
                        && !e.pvExtension.is_null()
                        && *(e.pvExtension as *const BOOL) != 0
                })
        } else {
            a.dwVersion >= WEBAUTHN_CREDENTIAL_ATTESTATION_VERSION_5 && a.bPrfEnabled != 0
        };
        let prf = if a.dwVersion >= CREDENTIAL_ATTESTATION_VERSION_7 {
            let secret = (*(made as *const Attestation7)).hmac_secret;
            (!secret.is_null()).then(|| bytes((*secret).pbFirst, (*secret).cbFirst)).filter(|p| p.len() == 32)
        } else {
            None
        };
        NewPasskey {
            credential_id: bytes(a.pbCredentialId, a.cbCredentialId),
            client_data: client_data_json.clone(),
            attestation_object: bytes(a.pbAttestationObject, a.cbAttestationObject),
            transport: transport.into(),
            prf_enabled: prf_enabled || prf.is_some(),
            prf,
        }
    };
    unsafe { (api.free_attestation)(made) };
    if passkey.credential_id.is_empty() || passkey.attestation_object.is_empty() {
        return Err(Failure::Failed("Windows made the passkey, but didn’t say what it is. Try again.".into()));
    }
    Ok(passkey)
}

/// A new passkey's PRF output, for one that only gives it when signing:
/// asks it once more, with a challenge of this PC's own, which the server
/// never sees (docs/protocol.md, Passkeys). None if it gives none.
pub fn prf_of(owner: HWND, rp_id: &str, credential_id: &[u8], origin: &str) -> Result<Option<Vec<u8>>, Failure> {
    let mut challenge = [0u8; 32];
    SystemRandom::new().fill(&mut challenge).expect("the system's random number generator");
    let req = PasskeyRequest { challenge: crate::proto::b64url(&challenge), rp_id: rp_id.into(), timeout_ms: 120_000, allow: vec![credential_id.to_vec()] };
    get(owner, &req, origin).map(|answer| answer.prf)
}

/// The credentials webauthn.dll is told about, pointing into `ids`.
fn credentials(ids: &mut [Vec<u8>]) -> Vec<WEBAUTHN_CREDENTIAL_EX> {
    ids.iter_mut()
        .map(|id| WEBAUTHN_CREDENTIAL_EX {
            dwVersion: WEBAUTHN_CREDENTIAL_EX_CURRENT_VERSION,
            cbId: id.len() as u32,
            pbId: id.as_mut_ptr(),
            pwszCredentialType: WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY,
            dwTransports: 0,
        })
        .collect()
}

/// Whether a NUL-terminated UTF-16 string is `s`.
unsafe fn wide_eq(p: PCWSTR, s: &str) -> bool {
    if p.is_null() {
        return false;
    }
    let mut n = 0;
    while unsafe { *p.add(n) } != 0 {
        n += 1;
    }
    unsafe { std::slice::from_raw_parts(p, n) }.iter().copied().eq(s.encode_utf16())
}

/// A copy of what webauthn.dll returned.
unsafe fn bytes(p: *const u8, n: u32) -> Vec<u8> {
    if p.is_null() || n == 0 { Vec::new() } else { unsafe { std::slice::from_raw_parts(p, n as usize).to_vec() } }
}

/// Asks for a passkey for `req`, as a browser at `origin` would. The window
/// belongs to `owner` (this app's window, or none).
pub fn get(owner: HWND, req: &PasskeyRequest, origin: &str) -> Result<PasskeyAnswer, Failure> {
    let api = api().filter(|a| a.version >= WEBAUTHN_API_VERSION_4).ok_or_else(too_old)?;
    let rp_id = wide(&req.rp_id);
    let mut client_data_json = req.client_data(origin);
    let client_data = WEBAUTHN_CLIENT_DATA {
        dwVersion: WEBAUTHN_CLIENT_DATA_CURRENT_VERSION,
        cbClientDataJSON: client_data_json.len() as u32,
        pbClientDataJSON: client_data_json.as_mut_ptr(),
        pwszHashAlgId: WEBAUTHN_HASH_ALGORITHM_SHA_256,
    };

    // Which passkeys it may be (empty: any of the site's).
    let mut ids: Vec<Vec<u8>> = req.allow.clone();
    let mut creds = credentials(&mut ids);
    let mut cred_ptrs: Vec<*mut WEBAUTHN_CREDENTIAL_EX> = creds.iter_mut().map(|c| c as *mut _).collect();
    let mut allow = WEBAUTHN_CREDENTIAL_LIST { cCredentials: cred_ptrs.len() as u32, ppCredentials: cred_ptrs.as_mut_ptr() };

    // PRF: the input, which webauthn.dll hashes into the hmac-secret salt.
    let mut prf_input = PASSKEY_PRF_INPUT.to_vec();
    let mut salt = WEBAUTHN_HMAC_SECRET_SALT { cbFirst: prf_input.len() as u32, pbFirst: prf_input.as_mut_ptr(), cbSecond: 0, pbSecond: null_mut() };
    let mut salts = WEBAUTHN_HMAC_SECRET_SALT_VALUES { pGlobalHmacSalt: &mut salt, cCredWithHmacSecretSaltList: 0, pCredWithHmacSecretSaltList: null_mut() };

    let options = WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS {
        // Version 7 of these options came with API version 7 (webauthn.h).
        dwVersion: if api.version >= WEBAUTHN_API_VERSION_7 {
            WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_7
        } else {
            WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_6
        },
        dwTimeoutMilliseconds: req.timeout_ms,
        CredentialList: WEBAUTHN_CREDENTIALS { cCredentials: 0, pCredentials: null_mut() },
        Extensions: WEBAUTHN_EXTENSIONS { cExtensions: 0, pExtensions: null_mut() },
        dwAuthenticatorAttachment: WEBAUTHN_AUTHENTICATOR_ATTACHMENT_ANY,
        dwUserVerificationRequirement: WEBAUTHN_USER_VERIFICATION_REQUIREMENT_REQUIRED,
        dwFlags: 0, // not WEBAUTHN_AUTHENTICATOR_HMAC_SECRET_VALUES_FLAG: these are PRF inputs, not raw salts
        pwszU2fAppId: null(),
        pbU2fAppId: null_mut(),
        pCancellationId: null_mut(),
        pAllowCredentialList: if cred_ptrs.is_empty() { null_mut() } else { &mut allow },
        dwCredLargeBlobOperation: 0,
        cbCredLargeBlob: 0,
        pbCredLargeBlob: null_mut(),
        pHmacSecretSaltValues: &mut salts,
        bBrowserInPrivateMode: 0,
        pLinkedDevice: null_mut(),
        bAutoFill: 0,
        cbJsonExt: 0,
        pbJsonExt: null_mut(),
    };

    let mut assertion: *mut WEBAUTHN_ASSERTION = null_mut();
    let hr = unsafe { (api.get_assertion)(owner, rp_id.as_ptr(), &client_data, &options, &mut assertion) };
    if hr != 0 || assertion.is_null() {
        return Err(match hr {
            NTE_USER_CANCELLED | HRESULT_CANCELLED => Failure::Cancelled,
            NTE_NOT_FOUND => Failure::NotFound,
            _ => Failure::Failed(format!("Windows couldn’t use the passkey (error 0x{:08X}). Try again, or use your password.", hr as u32)),
        });
    }
    let answer = unsafe {
        let a = &*assertion;
        let prf = (a.dwVersion >= 3 && !a.pHmacSecret.is_null())
            .then(|| bytes((*a.pHmacSecret).pbFirst, (*a.pHmacSecret).cbFirst))
            .filter(|p| p.len() == 32);
        PasskeyAnswer {
            credential_id: bytes(a.Credential.pbId, a.Credential.cbId),
            client_data: client_data_json.clone(),
            authenticator_data: bytes(a.pbAuthenticatorData, a.cbAuthenticatorData),
            signature: bytes(a.pbSignature, a.cbSignature),
            user_handle: bytes(a.pbUserId, a.cbUserId),
            prf,
        }
    };
    unsafe { (api.free_assertion)(assertion) };
    drop(client_data_json);
    Ok(answer)
}
