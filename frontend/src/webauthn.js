function requireWebAuthn() {
  if (!window.isSecureContext || !window.PublicKeyCredential || !navigator.credentials) {
    throw new Error('当前浏览器环境不支持 Passkey，请使用 HTTPS 或 localhost。')
  }
}

export async function createPasskeyCredential(options) {
  requireWebAuthn()
  const publicKey = {
    ...options,
    challenge: decodeBase64url(options.challenge),
    user: { ...options.user, id: decodeBase64url(options.user.id) },
    excludeCredentials: (options.excludeCredentials || []).map((item) => ({
      ...item,
      id: decodeBase64url(item.id)
    }))
  }
  const credential = await navigator.credentials.create({ publicKey })
  if (!credential) throw new Error('未创建 Passkey')
  return registrationCredentialToJSON(credential)
}

export async function getPasskeyCredential(options) {
  requireWebAuthn()
  const publicKey = {
    ...options,
    challenge: decodeBase64url(options.challenge),
    allowCredentials: (options.allowCredentials || []).map((item) => ({
      ...item,
      id: decodeBase64url(item.id)
    }))
  }
  const credential = await navigator.credentials.get({ publicKey })
  if (!credential) throw new Error('未选择 Passkey')
  return authenticationCredentialToJSON(credential)
}

function registrationCredentialToJSON(credential) {
  return {
    id: credential.id,
    rawId: encodeBase64url(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment || null,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: {
      clientDataJSON: encodeBase64url(credential.response.clientDataJSON),
      attestationObject: encodeBase64url(credential.response.attestationObject),
      transports: credential.response.getTransports?.() || []
    }
  }
}

function authenticationCredentialToJSON(credential) {
  return {
    id: credential.id,
    rawId: encodeBase64url(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment || null,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: {
      clientDataJSON: encodeBase64url(credential.response.clientDataJSON),
      authenticatorData: encodeBase64url(credential.response.authenticatorData),
      signature: encodeBase64url(credential.response.signature),
      userHandle: credential.response.userHandle ? encodeBase64url(credential.response.userHandle) : null
    }
  }
}

function decodeBase64url(value) {
  const normalized = String(value || '').replace(/-/g, '+').replace(/_/g, '/')
  const padded = normalized + '='.repeat((4 - normalized.length % 4) % 4)
  const binary = window.atob(padded)
  return Uint8Array.from(binary, (char) => char.charCodeAt(0)).buffer
}

function encodeBase64url(value) {
  const bytes = new Uint8Array(value)
  let binary = ''
  bytes.forEach((byte) => { binary += String.fromCharCode(byte) })
  return window.btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}
