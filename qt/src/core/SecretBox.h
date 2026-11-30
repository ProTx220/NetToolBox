#pragma once

#include <QString>

// Saved router passwords.
//   Windows: encrypted for the current user with DPAPI, kept in the address book ("dpapi:...").
//   Linux:   in the desktop keyring through the Secret Service API (GNOME Keyring, KWallet),
//            the address book only says "secret:<key>" (needs libsecret at build time).
//   Otherwise / no keyring running: base64 in the address book ("b64:..."), i.e. readable.
namespace SecretBox {
// `key` identifies the entry (the router id), `label` is what the keyring shows.
QString protect(const QString &key, const QString &plain, const QString &label = {});
QString unprotect(const QString &stored);
// Drops a keyring entry made by protect() (router removed, password no longer kept).
void forget(const QString &key);
// "DPAPI", "Secret Service" or "none": what protect() uses on this machine right now.
QString backend();
} // namespace SecretBox
