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
- At 14:45:14 UTC `Use an Existing Account` reached `bindAccount.action`
  and received its 100-byte success payload. No `/nav/auth` POST reached the
  VPS on that attempt. RPCS3 froze in `SceLoginServiceMain` at VSH PC
  `0x00588588`, where `stdu r1,-0xf0(r1)` crossed into an unmapped stack page.
  The thread ID matched `SceThreadPoolNpDormant8`, created with an 8 KiB
  stack. The local VSH 4.93 patch version 1.1 increases the stack for that
  pool to 24 KiB at `0x000D59C8`. RPCS3 logged all five patch entries applied
  after restarting. Sign-in with the patched stack remains unverified.
- With the 24 KiB stack, sign-in no longer froze but returned `8002A280`.
  The VPS capture confirmed TLS 1.2 traffic for the update-list fetch, which
  returned HTTP 200; no `/nav/auth` request reached nginx. The RPCS3 log
  recorded both `SceNpAacWorker` calls to `sys_ss_virtual_trm_manager(0x200e)`.
  The emulator stub returns success without writing the output buffer. VSH
  checks eight bytes of that buffer at `0x22f184` and `0x22f1d0`; the second
  mismatch returns `0x8002a280` at `0x22f1dc`. Local VSH patch version 1.2
  branches from `0x22f138` to `0x22f1fc` for the private PSN Reborn endpoint,
  which does not require the legacy platform passphrase. The TLS verification
  path is unchanged. Live sign-in with this patch is pending.
- With VSH patch 1.2, sign-in reached the NAV HTTPS connection but returned
  `80710A06`; nginx still saw no `/nav/auth` POST. The worker reached the
  NAV-specific Sony certificate callback, registered at `0x22efc4`. It
  checks for `SCEI DNAS Root 05` or tries a second TRM-backed platform
  passphrase, which the RPCS3 stub does not provide. Local VSH patch 1.3
  omits registration of that callback on the Reborn NAV client. The standard
  libhttp TLS verification path remains in use. Live sign-in is pending.
- At 15:05 UTC, VSH patch 1.3 reached `/nav/auth` over HTTPS. Nginx recorded
  replies of 0, 272, and 0 bytes, all HTTP 200. The 272-byte reply was the
  clock ticket; the other replies did not contain a ticket. XMB displayed
  `8002A214`. NAV rejection diagnostics were deployed at 15:07 UTC, with
  field lengths and validation flags only, to distinguish request format
  errors from account credential rejection on the next attempt.
- At 15:08 UTC, both NAV account requests passed request validation and
  reached account authentication, which rejected them. Both login and
  password fields were present. The clock request still returned 272 bytes.
  No account ticket was issued, so firmware ticket acceptance is unverified.
- At 15:33 UTC, both NAV account requests reached the account lookup, but
  neither matched an email in PostgreSQL. The account created during the
  earlier registration run is present and active. The saved login ID in the
  local XMB profile is binary; the registry value does not establish which
  login ID VSH sent. No credential values were recorded. A synthetic
  request confirmed nginx forwards `X-I-5-Status: NG; reason=14`; VSH parses
  that reason as hexadecimal at `0x22f4d8` and combines it with `0x8002a200`
  at `0x22f4f8`, producing the observed `8002A214`.
- At 15:40:41 and 15:40:43 UTC the live NAV requests again reached the
  account lookup with no email match. The clock request still succeeded.
- At 15:46 UTC a direct HTTPS request with the test account and its password
  returned `X-I-5-Status: OK` and a 480-byte account ticket. A separate invalid
  login probe confirmed the deployed `NG; reason=21` reply, which maps to
  `SCE_NP_AUTH_ERROR_INVALID_CREDENTIAL` (`8002A221`). XMB still needs to send
  the same login ID and accept the issued ticket.
- At 15:48 UTC the live login still found no matching email. On VSH 4.93,
  the `reason=21` response displayed Sony's device setup password QR screen.
  The server restored `reason=14` at 15:49 UTC to avoid that screen; a live
  HTTPS probe confirmed the restored header. Reborn account authentication
  is unchanged. The rejection log now reports login format flags without
  recording field values.
- At 15:51:47 UTC XMB received a 490-byte account ticket from `/nav/auth`.
  XMB then displayed “You cannot sign in using another user's sign-in ID
  (e-mail address).” The `accountid` in local user `00000001` matches the
  account ID bytes written by the server to the ticket envelope; local
  user `00000002` has no saved account binding. The comparison VSH actually
  makes after receiving the ticket has not been verified.
- At 15:54:10 and 15:54:12 UTC NAV rejected the submitted 23-byte login ID:
  no matching account was found. The test account email is 22 bytes.
  No new `bindAccount.action` reached nginx, and RPCS3 was still accessing
  local user `00000001`, so this attempt did not verify the second profile.
- At 15:58:31 UTC `Use an Existing Account` from local user `kosmos`
  returned the 100-byte successful `bindAccount.action` reply. RegCam then
  reported that the account is already associated with another local user.
  This is consistent with the matching `accountid` saved under `Kernel`.
  No subsequent NAV sign-in reached the VPS from this attempt.
- The VSH 4.93 ticket parameter table at `0x684558` defines the account ID
  as parameter 4 (tag `0x0002`, length 8); the Reborn ticket envelope uses
  that tag and length. This confirms the field layout only. It does not
  establish that VSH parsed or accepted the full ticket or its signature.
- At 16:01:13 and 16:01:15 UTC NAV again rejected a 23-byte login ID with
  no email match. The only ticket issued in the sequence was for clock
  synchronization. This attempt did not reach ticket acceptance in VSH.
- At 16:02:47 and 16:02:49 UTC NAV again received a 23-byte login ID and
  found no matching account. A later synthetic HTTPS probe independently
  confirmed the `NG; reason=14` header and empty body. These checks cover
  rejection handling; they do not validate the successful account ticket.
- At 16:07:58 and 16:08:00 UTC a temporary comparison established that
  removing one non-NUL ASCII control byte at offset 0 produced the exact
  normalized test email on both requests. NAV now strips one leading
  non-NUL ASCII control byte from `loginid` before authentication. The
  PostgreSQL test covers successful authentication with the prefix, wrong
  password rejection, and rejection of an embedded control byte. The fix
  was deployed at 16:09 UTC with the temporary diagnostics disabled.
- At 16:12:13 UTC the next live sign-in from `Kernel` received a 490-byte
  NAV account ticket. XMB then displayed the other user's Sign-In ID
  dialog. In local VSH 4.93, the branch at `0x244d54`–`0x244d5c` maps
  `0x8002a303` to `msg_same_id_signin` at `0x244f90`. This identifies the
  displayed error path, but not the upstream cause of the conflict.
- A subsequent live trace recorded NAV receiving 490 bytes and the sign-in
  callback returning `SCE_NP_ERROR_VARIANT_ACCOUNT_ID` (`0x8002aa0d`). VSH
  emits that status at `0x1bb944` when a nonzero expected account ID in
  `r31` differs from ticket parameter 4 in `r30` (`cmpd` at `0x1bb93c`).
  The runtime comparison showed that the parsed ticket ID matches the
  server; the local expected ID did not match and was not byte-reversed.
  VSH prepares the local ID at `0x243154` via `0x1f7294` and a signed
  hexadecimal conversion. The test account has its high bit set. Local
  patch 1.4 changes only the account-ID conversion call at `0x1f7280` to
  the unsigned 64-bit parser. RPCS3 reported all eight changes applied.
- At 16:49:34 UTC, the patched client received a 490-byte NAV ticket and
  advanced to `SceNpMain`, which retried DNS for
  `getprof.us.np.community.playstation.net`. The VSH URL builder at `0x221138`
  selects `POST /basic_view/sec/get_self_profile`. Local patch 1.5 changes
  that URL builder to use `https://psn.lcereborn.xyz` with the original
  path, method, and HTTP client. At 16:57:46 UTC, the deployed handler
  rejected an invalid ticket over verified HTTPS with HTTP 401. RPCS3
  reported all 31 VSH patch entries applied. At 17:01:09 UTC NAV issued
  another 490-byte ticket. `SceNpMain` then connected to the Reborn gateway
  on port 443 and closed the connection during TLS, before nginx received
  a profile POST. XMB reported `80710A06`. The community HTTP client registers
  a separate Sony DNAS callback at `0x22c504`; the callback at `0x22c8bc`
  requires the Sony DNAS root or recognizes selected Sony host prefixes.
  Local patch 1.6 omits that registration, retaining libhttp's default
  certificate and hostname verification. RPCS3 applied all 32 entries.
  At 17:04:27 UTC the client received a 490-byte NAV ticket and sent the
  self-profile POST over HTTPS. The gateway returned HTTP 401 and XMB
  displayed `80710028`. At 17:17:06 UTC the client sent a 635-byte decoded
  ticket field for the 490-byte NAV reply. The field retained the v4.0 header
  and the Reborn `0x3012` extension tag. At 17:26:25 UTC diagnostic verification
  of the first 490 bytes passed, including the service check. The final 145
  bytes contained nonzero data, so the initial zero-padding check rejected the
  request. The self-profile reader now uses the signed extension boundary in
  this fixed-size buffer and verifies the entire ticket up to that boundary.
  PostgreSQL tests cover both kinds of trailing bytes and modified signatures.
  At 17:42:58 UTC the live client received a 490-byte NAV ticket and its
  self-profile request returned HTTP 200 with 297 bytes. VSH then retried
  DNS for `updptl.us.np.community.playstation.net` and, about 62 seconds after
  the first lookup, tried `us.us.np.communication.playstation.net` before
  the sign-in timeout. Patch 1.7 routes the playtime POST to Reborn HTTPS
  and passes the Reborn hostname to the XMPP connection on TCP 5223 while
  preserving the logical JID domain. The Reborn XMPP listener negotiated
  TLS 1.2 with Windows trust and advertised `I5R-TICKET-AUTH`. At 17:48:49
  UTC, patch 1.7 received HTTP 200 for NAV and self-profile. RPCS3 logged a
  connection attempt to Reborn TCP 5223, but still retried the Sony playtime
  hostname. The URL dispatch table has two playtime builders (operations 20
  and 23). Patch 1.8 redirects both, along with console-info and media-info.
  At 17:57:48 UTC, patch 1.8 received HTTP 200 for NAV, self-profile and
  console-info. VSH retried `static-resource.np.community.playstation.net`
  for about 31 seconds, then opened a Reborn TCP 5223 connection and closed
  it after about 130 ms. XMB displayed `8002A535`. In the 4.93 VSH, one
  source of this code is the XMPP TLS connect/error path at `0x001CBCB4`–
  `0x001CBCEC`. This does not identify a specific TLS alert. The HTTPS and
  XMPP listeners present the same leaf certificate, but accept different
  TLS 1.2 ciphers. Patch 1.9 redirects the basic timer GET to
  `/np/resource/basic/ttl.xml` at the Reborn HTTPS origin (HTTP 200 in
  a standalone check). RPCS3 applied all 55 entries and detected USB
  DualShock 4. At 18:04:50 UTC, the live timer GET returned HTTP 200. On
  TCP 5223 the VSH ClientHello offered TLS 1.2 with RSA key exchange only;
  the listener returned fatal alert 40 before sending its certificate.
  The XMPP listener now also supports `TLS_RSA_WITH_AES_128_CBC_SHA`.
  After deployment at 18:08:28 UTC, OpenSSL negotiated `AES128-SHA` and
  verified the hostname and certificate; a probe with the 4.93 CA bundle
  received the `I5R-TICKET-AUTH` stream feature. A live XMB sign-in after
  this server change and visible profile remain unverified.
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
