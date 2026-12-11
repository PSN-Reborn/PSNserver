# RPCS3/Pier XMB acceptance

Use OpenPak Pier, not upstream RPCS3. Upstream RPCS3 does not provide native
PS3 XMB PSN sign-in. Pier is an RPCS3 fork that boots PS3 firmware 4.93 and
routes firmware service names through its configured DNS.

## Evidence boundary

Pier documents these requirements:

- User supplies PS3 firmware and games.
- The pinned commit has a public [development nightly](https://github.com/openpak/pier/releases/tag/nightly) for Windows x64 and Linux x86-64. The nightly tag moves; verify its commit and artifact digest before use.
- Firmware must trust the service CA.
- Pier's published OpenPak run depended on a firmware pin-check modification. That setup is outside PSN Reborn's acceptance scope.
- Normal XMB email/password sign-in is used. No separate emulator login exists.

Sources:

- [Pier protocol](https://github.com/openpak/pier/blob/acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a/docs/protocol.md)
- [Pier evidence](https://github.com/openpak/pier/blob/acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a/docs/evidence.md)
- [Pier deployment](https://github.com/openpak/pier/blob/acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a/docs/deploy.md)

## Gate 0: gateway prerequisites

Run against deployment before starting Pier:

```text
GET /readyz                         => 200 {"status":"ready"}
GET /np/resource/basic/ttl.xml     => 200 XML
POST /nav/auth serviceid=SCEI-0     => 200 clock ticket
POST /native/.../getCountries.action => 200 country TLV
```

Native account routes need:

- `PSN_NATIVE_TICKET_KEY`
- `PSN_TLS_CERT`
- `PSN_TLS_KEY`
- public HTTPS reachable by Pier
- PostgreSQL account with active status

Optional native XMPP needs:

- `PSN_NATIVE_XMPP_ADDR`
- TLS certificate containing service hostname
- firewall exposure for configured XMPP port

Resource signing keys are optional until firmware requests signed resources:

- `PSN_BASIC_RESOURCE_KEY`: exactly 20 bytes, supplied as 40 hexadecimal
  characters.
- `PSN_TROPHY_RESOURCE_KEY`: exactly 20 bytes, supplied as 40 hexadecimal
  characters.
- `PSN_MATCHING_RESOURCE_KEY`: exactly 20 bytes, supplied as 40 hexadecimal
  characters.

## Gate 1: Pier setup

1. Build Pier from pinned commit `acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a` or use a verified nightly for that commit. The tested Windows archive SHA-256 is `a0ac83726ac2b2fb757174ca42f2cda62b9557674b1fcd49caf3dc64623e27e7`.
2. Supply authorized PS3 firmware 4.93 and the external key file required by this Pier build (`OPENPAK_PS3_KEYS_FILE`).
3. Start Pier from a persistent location with its own profile/cache directories. Do not install it under Windows `AppData\Local\Temp`.
4. Configure DNS so every required PS3 service name resolves to gateway.
5. Verify TLS using the client's supported trust configuration. If the client
   rejects the endpoint under normal verification, mark the run blocked at TLS.
6. Record Pier commit, firmware hash, OS, GPU, gateway hostname, and DNS map.

Do not call upstream RPCS3 XMB failure. It is a different client path.

## Gate 2: XMB flow

Capture only gateway-owned traffic and record timestamps, HTTP status, route,
TLS result, and sanitized response sizes. Never store passwords or ticket
contents.

Expected order:

1. Network setup and DNS.
2. Basic resource and clock requests.
3. Country discovery.
4. Account binding or sign-in.
5. Self profile and avatar/resource reads.
6. Friends/XMPP TLS stream.
7. Trophy discovery/sync if firmware reaches those routes.

Pass requires successful XMB sign-in and profile display. Trophy, friends,
presence, and messaging remain separate results.

## Current blockers

- Public HTTPS readiness passes. Pier's ability to trust the endpoints under
  normal client verification remains unverified.
- Native ticket cryptography in PSN Reborn is project-owned Ed25519. Sony/Pier
  acceptance remains unverified.
- User-provided `PS3UPDAT.PUP` was identified as 4.93 and matched [Sony's download](https://www.playstation.com/en-us/support/hardware/ps3/system-software/): size `206197916` bytes and MD5 `A2B60B6AC1D2E49E230144345616927C`.
- The public PUP HMAC key validated all nine firmware entries independently. With that key configured via `OPENPAK_PS3_KEYS_FILE`, Pier still reported `Hash check failed` and logged no key load. The [pinned PUP validator](https://github.com/openpak/pier/blob/acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a/rpcs3/Loader/PUP.cpp) reads `PUP_KEY` without calling the [external key loader](https://github.com/openpak/pier/blob/acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a/rpcs3/Crypto/key_vault.cpp), which points to a key initialization issue in the installer.

## Offline boot test

Official RPCS3 `v0.0.44-20769-33afa21f` extracted the original 4.93 PUP. Its headless installer exited with `0xC0000409`, but the extracted tree contained `vsh.self` and declared `release:04.9300:`. Pier launched that `vsh.self` with a local external key file and `Internet enabled: Disconnected`. The clean profile mounted the RPCS3-extracted `dev_flash`, `dev_flash2`, and `dev_flash3`; Pier loaded external keys and reached VSH. The first run timed out during Vulkan device enumeration, fell back to OpenGL, and failed with `Invalid OpenGL texture definition`. After closing the other Pier instance, the clean-profile retry showed a responsive Vulkan window for `vsh.self` at the 45-second check. Menu interaction and gateway traffic remain unverified.

## Result record

| Run | Pier commit | Firmware | Gateway | Sign-in | Profile | XMPP | Trophies | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Offline VSH running | `acfbd6ab750a5c652396c6acfdfd3bfd35ffb16a` | 4.93, SHA-256 `158471FD834F8EA8036136B6AAB43CD86C7BA73D79CA30E0AF3C0FE0001CF365` | `https://psn.lcereborn.xyz` ready; XMPP TLS `:5223` ready | Pending | Pending | TLS endpoint verified; XMB stream pending | Pending | Windows x64, GeForce GTX 1650; VSH running from RPCS3-extracted firmware; DNS mapping not exercised |
