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

- Public HTTPS readiness and TLS 1.2 verification pass using the original 4.93
  CA directory. Include the 29 PEM certificates embedded in `CA_LIST.cer`;
  omitting this bundle incorrectly excludes ISRG Root X1.
- The native registration wizard no longer shows `80023087` after submitting
  a test date of birth. RegCam's settings decoder (`0xd8f58`, relative to
  the 4.93 RegCam text base) requires TLV `0x005f` with a 60-byte payload.
  The original `startReg` returned only the four-byte result; Nginx now
  records HTTP 200 with 68 bytes from the wizard. At 11:45:24 UTC on
  2026-12-12, the wizard advanced to `POST /native/reg/getSecQ.action`,
  which returned HTTP 404 and produced `80023017`. A four-byte success
  response from that endpoint produced `80023087`: RegCam's list decoder
  expects a list of entries tagged `0x0061`. At 12:09:04 UTC, the wizard
  received the 141-byte question list and opened Terms of Service and User
  Agreement / Privacy Policy. The legal screen kept loading while RPCS3
  logged repeated DNS queries for `legaldoc.dl.playstation.net`. A separate
  diagnostic profile mapped that hostname to its then-current DNS answer.
  XMB followed the HTTP-to-HTTPS redirect and displayed Sony's terms with
  `Accept (1/2)` enabled. The RegCam patch now points both legal document
  URLs to PSN Reborn over HTTPS. On the test deployment the wizard fetched
  `/ps3-eula/psn/us_tosua_privacy_en.html` (HTTP 200) and displayed the test
  service and data notices. RegCam tries `.dat` first and falls back to HTML.
  The notices are for test registration. At 12:24:37 UTC, XMB accepted the
  four-byte success response from `POST /native/reg/acptEula.action` and
  opened the e-mail and password form. Full account creation and profile
  display are pending.
- The optimized RPCS3 run froze in `RegCam BrowseCommand`, with a null
  read at module offset `0x4836c` before any credential request reached
  Nginx. `getSecQ` must wrap each question string in a `0x0060` element
  inside its `0x0061` entry; otherwise RegCam's per-entry decoder rejects
  the question and its ID is not added to the credential form's list. With
  the 153-byte response, the optimized build submitted test credentials at
  12:32:39 UTC without freezing. `POST /native/reg/setCred.action` returned
  HTTP 404 and the wizard displayed `80023017`. The test deployment now
  validates the `account.*` form fields over HTTPS and returns a four-byte
  acknowledgement. This step does not create an account or store credentials.
- On the open XMB instance, the wizard reached the name form after
  `setCred.action`. At 12:46:24 and 12:46:37 UTC, `setName.action` returned
  HTTP 404. The test deployment now validates `account.firstName`,
  `account.lastName`, and optional `account.gender`. An HTTPS probe with
  synthetic fields returned HTTP 200 and four zero bytes. At 12:48:59 UTC,
  XMB accepted that response and immediately requested `getProv.action`,
  which returned HTTP 404. Returning native status `0x04` over HTTPS let
  XMB advance at 13:04:40 UTC, but the address fields were missing and
  Continue did not work. The test deployment now returns the US state list
  in RegCam's `0x0037` list format, with `0x0036` names and empty `0x003b`
  city lists. The live HTTPS probe returned HTTP 200 and 4,636 bytes.
  At 13:17:10 UTC, XMB received all 4,636 bytes, but the address screen
  remained blank. RegCam copies `startReg` settings payload offset `0x04`
  into registration state offset `0x2b8` (`0x6e8bc`); the address form
  dispatcher at `0x530dc` only handles values 1 through 8. Layout 1 builds
  the street, city, state, and ZIP fields. The deployed `startReg.action`
  now sends layout 1 for US registrations. A live HTTPS probe confirmed
  the 68-byte reply and preserved adult account type. The 13:25–13:26 UTC
  XMB run still showed a blank form. The initial fix read only `country`,
  while the firmware encoder can prefix this field along with the date
  fields. The server now accepts the country under the same prefix as the
  date; the deployment probe verifies `.country` and `.yob` together.
  After restarting RPCS3, XMB displayed the street, city, state, and ZIP
  fields. At 13:34:31 and 13:35:07 UTC, submitting the address reached
  `setResAddr.action`, which returned HTTP 404 and surfaced as `80023017`.
  The deployed route now acknowledges a nonempty, parseable test form with
  four zero bytes without retaining the address. The HTTPS deployment probe
  passed. At 13:38:40 UTC, XMB accepted the address response and displayed
  the marketing preferences screen. At 13:38:54 and 13:39:16 UTC,
  `setOptIn.action` returned HTTP 404 and surfaced as `80023017`.
  The deployed handler now acknowledges the optional `scexOptinFlag` and
  `affiliatesOptinFlag` fields. The live HTTPS probe with both flags false
  returned four zero bytes. At 13:43:18 UTC XMB accepted that response;
  Confirm then reached `submitReg.action` at 13:43:26 and 13:43:50 UTC,
  both HTTP 404. RegCam 4.93's submit encoder (`0xe11e0`) serializes
  `transactionId` as an unsigned decimal, with no credentials in that
  request. At 14:01:54 UTC a temporary HTTPS probe confirmed that XMB
  returned the registration cookie at Confirm and omitted `transactionId`.
  The probe rejected Confirm without creating an account. At 14:14:44 UTC
  the replacement deployment passed HTTPS checks for the registration
  cookie, address, opt-in, rejection of incomplete Confirm, and session
  cleanup. Separate PostgreSQL 14 tests verified account and profile
  creation at Confirm, isolation between cookie sessions, repeated Confirm,
  and authentication using the new account. XMB acceptance of the success
  response remains unverified.
- At 14:30 UTC XMB displayed “The information you entered is not valid”
  after `setCred.action`. Server diagnostics confirmed that only the
  password length check failed. At 14:32 UTC the VPS restored the eight-byte
  minimum advertised by the XMB form, with the web API minimum unchanged.
  The PostgreSQL registration test passed using an eight-character password.
- On the next XMB run, `setCred.action`, `setOid.action`, `setName.action`,
  `setResAddr.action`, and `setOptIn.action` succeeded. Confirm at 14:36:14 UTC
  and its retry at 14:36:33 UTC returned a 132-byte success payload, but
  XMB displayed `80023087`. RegCam's service decoder (`0xdc5a8`) searches
  for the `0x006d` list after `0x006e`; the server now emits that list
  with zero entries. Acceptance of the updated payload on XMB is pending.
  The VPS database recorded one account and one profile in that Confirm
  window. The corrected server passed the PostgreSQL registration test and
  was deployed at 14:40 UTC. TLS 1.2 was verified again with the firmware CAs.
- Mapping `auth.np.ac.playstation.net` to the gateway IP fails hostname
  validation (`SEC_E_WRONG_PRINCIPAL` with Windows trust). Changing DNS alone
  does not make the endpoint valid for that hostname.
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

## PSN Reborn RPCS3 fork: Windows network probe

- [Build `6307b3fe`](https://github.com/kkerneldev/rpcs3/actions/runs/48908712666) ran original firmware 4.93 with `xmb-network-probe.yml` in an isolated portable profile. `eth0` reached link-up, DHCP issued an offer and ACK, and the guest reached `bound` at `192.168.1.71/24` with gateway `192.168.1.254` and DNS `127.0.0.1`.
- `DnsHook` recorded queries for `us.np.stun.playstation.net` and `ena.net.playstation.net`; no answers for those names were observed. Neither the configured update-host override nor HTTPS was exercised from VSH.
- VSH displayed the system-storage database rebuild dialog. The keyboard PS mapping triggered the prohibited icon, and the dialog remained open. The boot log showed the unimplemented `sys_fs_truncate2` call after opening `/dev_hdd0/vm/vm0`. Setting `vm0` to the requested `0x1e000000` bytes in the isolated profile did not clear the dialog on the next boot. [Build `6a11e302`](https://github.com/kkerneldev/rpcs3/actions/runs/48949010437) contains the syscall implementation; its effect on the VSH boot still needs verification.
- No credentials were sent during the initial VSH network probe. XMB sign-in and profile display remain unverified.
- A USB DualShock 4 connected as player 1 on `6307b3fe`. The user confirmed the rebuild and reached XMB network settings. The Easy wizard tried PPPoE and showed `80130409` after DHCP had already issued an ACK. A later PSN attempt showed DNS error `80710102`; the VSH log recorded repeated queries for `feu01.ps3.update.playstation.net`, which was absent from that profile's override list.
- The Windows `6a11e302` archive matched the GitHub release digest `8a82e742e58207427d314a935da79186e2e7fa14741c40bf24d3e4b1bc2e2adc`. A new portable profile loaded original 4.93 and the USB DualShock 4. The updated diagnostic config adds only the observed European update host to the prior two overrides. [Launcher packaging run `48954096919`](https://github.com/PSN-Reborn/PSNreLauncher/actions/runs/48954096919) was dispatched after publication of the new runtime.
- `6a11e302` logged `sys_fs_truncate2` and truncated `/dev_hdd0/vm/vm0` to `503316480` bytes. After restart, VSH resolved `feu01.ps3.update.playstation.net` through the override and attempted port 80, then resolved `psn.lcereborn.xyz` and attempted port 443 on `84.235.187.134`. This proves the DNS replies and connection attempts, not a successful VSH TLS handshake.
- The PSN account screen displayed both `Create a New Account (New Users)` and `Use an Existing Account`. The `RegCam BrowseCommand` thread queried `native-ps3.np.ac.playstation.net`; no answer was observed. A credential-free host probe forcing that name to `84.235.187.134:443` failed with `SEC_E_WRONG_PRINCIPAL`. This hostname was not added to the account routing map. Existing account binding is implemented on the gateway; the native account-creation request and response still need a verified protocol source or observed client traffic.
- With the local 4.93 endpoint patch, RPCS3 logged both VSH and RegCam patch application and `RegCam BrowseCommand` attempted `84.235.187.134:443`. The registration button still displayed the Sony URL and QR; the URL is embedded in the localized `regcam_plugin.rco` text. Local patch revision 1.1 branches from RegCam segment 0 offset `0x565C4` to `0x56604`, the alternate branch that calls native registration state `0x1A` when its existing check passes. The updated flow, successful TLS, and account creation remain unverified.
- Revision 1.1 displayed the native registration wizard instead of the Sony QR, then error `80023D10`. The wizard thread repeatedly queried `nsx.sec.np.dl.playstation.net` with no observed reply. A Windows HTTPS probe to the PSN Reborn `NSXVID-PN.P3.US-REGTOP.xml` route returned HTTP 200 with an empty NSX document. Revision 1.2 rewrites six verified RegCam NSX and event URL strings to the PSN Reborn host. Firmware TLS verification remains unchanged; console acceptance of the response is unverified.
- Revision 1.2 applied all nine RegCam edits. `BrowseNSX` and `BrowseCommand` reached the gateway, which returned 200 for `getCountries.action` and the registration XML, followed by 404 for `startReg.action`. In the local 4.93 RegCam disassembly, `0xd1118` selects operation `0x21`, `0xe4dcc` reads the four-byte result, and `0xd57fc` dispatches additional result parsing only for other operations.
- The gateway update on 2026-12-12 replaced the `startReg.action` HTTP 404, which RegCam maps to `80023017` (segment 0 offset `0xe4f34`), with HTTP 200 and four zero result bytes. The tag release workflow checks this live endpoint before publishing; the HTTP check does not verify that the wizard advances. The host-side firmware CA preflight is run separately using a local firmware installation.
