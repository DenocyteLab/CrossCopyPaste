//! Asking for a passkey with Windows' own window (webauthn.dll): Windows
//! Hello, a phone, or a security key. It's loaded when needed, so the app
//! still starts on a Windows without it.
//!
//! The passkey is asked for the PRF extension (docs/protocol.md, Passkeys);
//! webauthn.dll turns the PRF input into the authenticator's hmac-secret salt
//! itself, as browsers do, so a passkey made in a browser unlocks here too.

use crate::cloud::{PASSKEY_PRF_INPUT, PasskeyAnswer, PasskeyRequest};
use super::util::wide;
use std::ptr::{null, null_mut};
use std::sync::OnceLock;
use windows_sys::Win32::Foundation::HWND;
use windows_sys::Win32::Networking::WindowsWebServices::{
    WEBAUTHN_API_VERSION_4, WEBAUTHN_API_VERSION_6, WEBAUTHN_ASSERTION, WEBAUTHN_AUTHENTICATOR_ATTACHMENT_ANY,
    WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS, WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_6,
    WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_7, WEBAUTHN_CLIENT_DATA, WEBAUTHN_CLIENT_DATA_CURRENT_VERSION,
    WEBAUTHN_CREDENTIAL_EX, WEBAUTHN_CREDENTIAL_EX_CURRENT_VERSION, WEBAUTHN_CREDENTIAL_LIST, WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY,
    WEBAUTHN_CREDENTIALS, WEBAUTHN_EXTENSIONS, WEBAUTHN_HASH_ALGORITHM_SHA_256, WEBAUTHN_HMAC_SECRET_SALT,
    WEBAUTHN_HMAC_SECRET_SALT_VALUES, WEBAUTHN_USER_VERIFICATION_REQUIREMENT_REQUIRED,
};
use windows_sys::Win32::System::LibraryLoader::{GetProcAddress, LOAD_LIBRARY_SEARCH_SYSTEM32, LoadLibraryExW};
use windows_sys::core::{HRESULT, PCWSTR};

type GetApiVersion = unsafe extern "system" fn() -> u32;
type GetAssertion = unsafe extern "system" fn(
    HWND,
    PCWSTR,
    *const WEBAUTHN_CLIENT_DATA,
    *const WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS,
    *mut *mut WEBAUTHN_ASSERTION,
) -> HRESULT;
type FreeAssertion = unsafe extern "system" fn(*const WEBAUTHN_ASSERTION);

struct Api {
    version: u32,
    get_assertion: GetAssertion,
    free_assertion: FreeAssertion,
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
        Some(Api { version: version(), get_assertion, free_assertion })
    })
    .as_ref()
}

/// Whether this Windows can sign in with a passkey that unlocks: version 4 of
/// the API brought PRF (Windows 11, and recent Windows 10).
pub fn available() -> bool {
    api().is_some_and(|a| a.version >= WEBAUTHN_API_VERSION_4)
}

/// Why no passkey came back.
pub enum Failure {
    /// The window was closed, or timed out: nothing to say.
    Cancelled,
    Failed(String),
}

// HRESULTs webauthn.dll answers with when the person backs out.
const NTE_USER_CANCELLED: HRESULT = 0x8009_0036_u32 as HRESULT;
const HRESULT_CANCELLED: HRESULT = 0x8007_04C7_u32 as HRESULT; // ERROR_CANCELLED
const NTE_NOT_FOUND: HRESULT = 0x8009_0011_u32 as HRESULT;

/// Asks for a passkey for `req`, as a browser at `origin` would. The window
/// belongs to `owner` (this app's window, or none).
pub fn get(owner: HWND, req: &PasskeyRequest, origin: &str) -> Result<PasskeyAnswer, Failure> {
    let api = api().filter(|a| a.version >= WEBAUTHN_API_VERSION_4).ok_or_else(|| {
        Failure::Failed("This version of Windows can’t sign in with a passkey. Update Windows, or sign in with your password.".into())
    })?;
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
    let mut creds: Vec<WEBAUTHN_CREDENTIAL_EX> = ids
        .iter_mut()
        .map(|id| WEBAUTHN_CREDENTIAL_EX {
            dwVersion: WEBAUTHN_CREDENTIAL_EX_CURRENT_VERSION,
            cbId: id.len() as u32,
            pbId: id.as_mut_ptr(),
            pwszCredentialType: WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY,
            dwTransports: 0,
        })
        .collect();
    let mut cred_ptrs: Vec<*mut WEBAUTHN_CREDENTIAL_EX> = creds.iter_mut().map(|c| c as *mut _).collect();
    let mut allow = WEBAUTHN_CREDENTIAL_LIST { cCredentials: cred_ptrs.len() as u32, ppCredentials: cred_ptrs.as_mut_ptr() };

    // PRF: the input, which webauthn.dll hashes into the hmac-secret salt.
    let mut prf_input = PASSKEY_PRF_INPUT.to_vec();
    let mut salt = WEBAUTHN_HMAC_SECRET_SALT { cbFirst: prf_input.len() as u32, pbFirst: prf_input.as_mut_ptr(), cbSecond: 0, pbSecond: null_mut() };
    let mut salts = WEBAUTHN_HMAC_SECRET_SALT_VALUES { pGlobalHmacSalt: &mut salt, cCredWithHmacSecretSaltList: 0, pCredWithHmacSecretSaltList: null_mut() };

    let options = WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS {
        dwVersion: if api.version >= WEBAUTHN_API_VERSION_6 {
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
            NTE_NOT_FOUND => Failure::Failed("There’s no passkey for Cross Copy Paste on this PC, or on what you chose. Sign in with your password, then add one on the web.".into()),
            _ => Failure::Failed(format!("Windows couldn’t use the passkey (error 0x{:08X}). Try again, or sign in with your password.", hr as u32)),
        });
    }
    let answer = unsafe {
        let a = &*assertion;
        let bytes = |p: *const u8, n: u32| if p.is_null() || n == 0 { Vec::new() } else { std::slice::from_raw_parts(p, n as usize).to_vec() };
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
