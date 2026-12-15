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
  received the `I5R-TICKET-AUTH` stream feature. At 18:16:47 UTC the live
  XMB client returned `unknown certificate` over TLS. The two calls at
  `0x001CEC0C` and `0x001CEC40` load only mask `0x1f` (the five DNAS roots).
  Patch 1.10 reads the ISRG Root X1 record at `0x00703200`, using the stock
  loader `0x00588FE0` with the original path, offset, PEM size and SHA-1
  integrity check. The recorded SHA-1 matched the installed firmware.
  The XMPP certificate verification callback remains installed. At 18:24
  UTC, patch 1.10 failed before opening TCP 5223: the file trace showed a
  26,876-byte read instead of a 1,970-byte PEM read. The certificate loader
  had received offset and length in reversed registers. Patch 1.11 fixes
  the order (`r7` offset, `r8` length), but the XMPP callback then read
  through an empty CA slot. Patch 1.12 limits that loop to the populated
  slot. At 18:30 and 18:32 UTC the live XMB negotiated XMPP TLS and showed
  `Kernel` online in Friends. Patch 1.13 routes the separate public profile
  POST (`0x00221394`) to Reborn HTTPS. A direct endpoint check returned
  HTTP 200, but the 18:37 live runs returned to Sign In a few seconds after
  XMPP TLS; no public profile POST from VSH reached nginx. Full profile
  card display remains unverified. At 18:41 UTC patch 1.13 completed XMPP
  resource bind, but opening the card loaded `profile_plugin` and retried
  `static-resource.np.community.playstation.net` until `80710102`. Patch
  1.14 routes the trophy-status discovery GET (`0x00221840`) to Reborn
  HTTPS. The VPS returns HTTP 503 for that endpoint while trophy resource
  signing is unconfigured. Patch 1.14 also branched back into URL
  concatenation for existing POSTs, causing an unmapped read at `0x39`
  in `strlen` on `SceNpMain`. Patch 1.15 branches directly to the original
  POST method selection at `0x002236A0` after URL construction. At 18:48
  UTC patch 1.15 completed XMPP bind; both live trophy-status requests
  reached Reborn and returned 503, producing `8002A10D`. Configuring the
  trophy resource key on the VPS changed the response to HTTP 200 with a
  signed `nptrophy` maintenance document. The first key selected the wrong
  resource type. After correcting the key, firmware 4.93 returned `8002A4A9`,
  the trophy-specific result for `status="maintenance"` in the VSH status
  parser at `0x00225CA8`. The VPS now serves signed `status="alive"` with
  `trophy-fqdn` set to `psn.lcereborn.xyz`. At 19:05 UTC, live XMB requests
  to public profile, trophy summary, modified titles, and latest trophies
  all returned HTTP 200. The `Kernel` card rendered in XMB with its online
  indicator, level 1, and zero trophies. Trophy sync remains unverified.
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

### Friends card colors and full-size avatars on Windows

- On XMB 4.93 with RPCS3 `2d09f6bd` and the [launcher card patch](https://github.com/PSN-Reborn/PSNreLauncher/commit/068f346), the full Kernel and Kosmos cards loaded their stock avatars. `explore_plugin` previously called `strlen(NULL)` after a successful avatar load when `Person:Common.altThumbnail` was missing. The patch skips that assignment and retains the primary image.
- Kosmos selected orange in the native 20-color palette. On the deployed server, `POST /basic_update/sec/update_self_profile` returned HTTP 200 and PostgreSQL stored `ucbgp` value `00000001ff6c00ff`. The card stayed orange after closing and reopening. After switching to Kernel and signing in, Kernel opened Kosmos's Friends card and saw the same orange frame and avatar (`psn-card-color-kernel-reads-kosmos.png`). XMPP remained connected. The PostgreSQL 14 integration test also verified that malformed colors are rejected and unrelated profile updates preserve the saved color.

### Minecraft trophy registration on Windows

- On RPCS3 `21464756`, a direct boot of Minecraft `NPUB31419` as user `00000002` reached `sceNpTrophyRegisterContext` for `NPWR05636_00`, followed by `sceNpTrophyGetGameInfo` and `sceNpTrophyGetTrophyUnlockState`. The game installed `TROPCONF.SFM` (16,310 bytes) and `TROPUSR.DAT` (19,664 bytes). After a restart, registration reopened the existing context (`trp_status=3`). The type-6 table in `TROPUSR.DAT` contained 94 entries and zero unlocks.
- Play Tutorial stopped at `Initializing server / Finalizing…`. The log recorded `CELL_SAVEDATA_ERROR_CBRESULT` during options and save-cache loads; it does not establish the cause of the stall. `psn-minecraft-finalizing.jpg` and `psn-minecraft-tutorial-21464756.log` in the local OpenCode temp directory capture this run.
- Before testing the new syscall 861 build, PostgreSQL contained 94 Minecraft trophy definitions and zero unlocks; nginx current and rotated access logs contained zero `POST /trophy/sec/sync_trophies` requests. This direct boot does not verify launch from XMB Game or trophy synchronization.

### Kosmos Friends checks on RPCS3 `21464756`

- Signing in as Kosmos showed `You have received a message.` Friends → Message Box → Received listed one copy of the `ggbbnn` test message from Kernel. Opening it rendered the text. PostgreSQL `native_message_delivery` returned `5|t`. Local screenshots: `psn-kosmos-xmb-after-login.jpg`, `psn-kosmos-received.jpg`, `psn-kosmos-received-open.jpg`.
- Start New Chat → Text Chat accepted the default room name, then returned `8002242D`. `SceNpMatching2Send` queried `agent-22001.ww.np.matching.playstation.net` and attempted a TCP connection on port 3478. `SceNpMatching2Recv` hit `SYS_NET_EOPNOTSUPP` in `sys_net_bnet_recvfrom` and shut down that socket. No room creation was observed in the server journal. Evidence: `psn-kosmos-text-chat-result.jpg` and `psn-kosmos-xmb-chat-21464756.log`.
- A second run with `sys_net: Trace` showed `recvfrom(len=1, flags=0x40)` followed by `recvfrom(len=3, flags=0x40)` on the same stream. The error followed the three-byte read. `21464756` suppresses the unsupported Winsock `MSG_WAITALL` flag only for one-byte stream reads.
- RPCS3 [`52096cbb6`](https://github.com/kkerneldev/rpcs3/commit/52096cbb6) accumulates Windows stream reads in the guest syscall instead of passing `MSG_WAITALL` to Winsock. Release x64 `emucore` compiled; [Windows CI `49085435744`](https://github.com/kkerneldev/rpcs3/actions/runs/49085435744) and a live chat run are pending.
- Account Management opened for Kosmos (`authenticate.action`: HTTP 200, 222 bytes). Selecting Account Information left the same menu visible; no `verifyAccountPass.action` appeared in the nginx sample. Evidence: `psn-kosmos-account-information-result.jpg`.
- After deploying the CAM selector fix, `POST /native/cam/authenticate.action` returned `200 222` at `08:19:00 UTC`. On the same RPCS3 build and profile, Account Information opened its native submenu: Sign-In ID, Password, Name, Address, Avatar, Profile, and Notification Preferences (`psn-cam-deployed-information.jpg`). Avatar opened its selector and displayed the current avatar; nginx recorded `GET /np/resource/basic/ps3-avatar.png` as `200 5736` (`psn-cam-deployed-avatar-result.jpg`). Password still opened the Sony account-management QR screen (`psn-cam-deployed-password.jpg`); no `verifyAccountPass.action` was observed. No account fields were changed.
- Opened all seven items as Kosmos on XMB 4.93. Sign-In ID, Password, Name and Address showed the Sony QR (captures `psn-cam-signin-id-open.png`, `psn-cam-deployed-password.jpg`, `psn-cam-name-open.png`, `psn-cam-address-open.png`). Selecting an avatar and submitting a different Profile language initially returned `8002A402` (`psn-cam-avatar-change-result.png`, `psn-cam-profile-language-result.png`). Notification Preferences displayed its form; nginx recorded `getOptIn.action` and `setOptIn.action` as HTTP 404 at `08:27:20` and `08:27:51` UTC.
- Local VSH patch 1.20 was applied by RPCS3. Selecting and confirming the new avatar sent `POST /basic_update/sec/update_self_profile` to Reborn at `08:35:43 UTC`; the Profile language submission sent the same POST at `08:37:08 UTC`. Both reached nginx and returned HTTP 404 before the server handler was added. The avatar selection remained unsaved (`psn-cam-120-avatar-submit.png`, `8002A10D`). A debugger probe at VSH `0x215BFC` confirmed the Profile XML fields `ticket`, `env`, `language1`, `language2`, `language3`, and `avatar size="m"`; no ticket contents were recorded.
- After migration `013_native_profile_languages.sql` and server deployment, Kosmos changed My Languages 1 from English (United States) to English (United Kingdom). XMB displayed `Update completed.` (`psn-cam-profile-live-result.png`); reopening Profile showed the new language (`psn-cam-profile-live-reopen.png`). Nginx recorded `POST /basic_update/sec/update_self_profile` at `08:47:54 UTC` as `200 358`; PostgreSQL `profiles.native_language1` changed from `1` to `18`. The full isolated PostgreSQL server test passed, including signed profile update, rejection of a modified ticket, and clearing an optional language. Launcher suite: 52 passed.
- RPCS3 Windows `cbac00d030b3f968837b26c533ef753efdbaacc0` booted XMB 4.93 with the existing runtime. Release archive SHA-256: `bbd474593d6afe3d864625ac0adf4090763b6c5858e801b0d3d45152d678d34a`. At `08:51:31 UTC`, Trophy Collection fetched discovery and all three privacy read routes with HTTP 200. Manual `Sync with Server` created a 384-byte `_TROPSYS_/TROPSYS.DAT` and displayed `Sync operation completed.` (`psn-trophy-cbac-sync-result.png`). This run had no local unlocks, no `sync_trophies` POST, and zero `trophy_unlocks` rows.
- On `cbac00d0`, Kosmos still got the locale/date form on entering What's New (`psn-whatsnew-cbac.png`); the previous restart check with both tiles was under Kernel. The Avatar picker loaded the stock catalog, but confirming the first tile gave `8002A10D` (`psn-avatar-cbac-selected.png`, `psn-avatar-cbac-result.png`). A live breakpoint at VSH `0x215BFC` showed `profile` with `ticket`, `env`, and `<avatar size="l" id="2117"/>`. No ticket contents were recorded.
- With Explore patch 1.2, Kosmos opened What's New after restarting RPCS3 and signing in without reentering the date. Both tiles were visible (`psn-whatsnew-12-kosmos.png`), and selecting Minecraft opened its HTTPS information page in the PS3 browser (`psn-whatsnew-12-minecraft-page.png`). Nginx recorded HTTP 200 for the US XML at `09:09:36 UTC`, both JPEGs at `09:09:50 UTC`, and the Minecraft page at `09:10:18 UTC`. The stock cache could keep country/language while its date was zero; Explore `0x20A6CC` now reads the cached date to decide whether to retry the registry read.
- A second restart under Kosmos kept the date in the registry and showed both tiles again (`psn-whatsnew-12-second-boot-tiles.png`). Manual Trophy Collection sync reached `Sync operation completed.` (`psn-trophy-whatsnew12-sync-result.png`); `get_modified_title_privacy` returned HTTP 200 at `09:21:27 UTC`. `trophy_unlocks` still had zero rows and no upload was observed.
- Windows CI build `52096cbb` booted XMB with the existing Kosmos profile. Archive SHA-256: `6e400b5c761676032d3ee9b4de80d5376b583f0341e8e6ede9f51d396b7792ca`. Text Chat room creation advanced past the previous `MSG_WAITALL` failure, opened Matching2 connections on ports 3478 and 443, and then showed `80022B0A` (`psn-52096-chat-after-create.png`). No two-player chat was confirmed.
- Migration `014` was applied on the VPS. Live RegCam tracing identified the `80023087` read failure: state `9` called the `0x68` decoder at `0xD8B18`; the old response sent `0x69`. With the corrected response, Kosmos reopened Notification Preferences in XMB 4.93 on `52096cbb` and saw both boxes checked (`psn-optin68-before.png`). At `09:52:51 UTC`, clearing only the affiliates checkbox and confirming sent `POST /native/cam/setOptIn.action` (HTTP 200, 4 bytes); XMB showed `Update completed.` (`psn-optin68-save.png`). Reopening sent `POST /native/cam/getOptIn.action` at `09:53:10 UTC` (HTTP 200, 16 bytes) and showed PlayStation checked, affiliates unchecked (`psn-optin68-reopened.png`). PostgreSQL matched: `native_scex_opt_in=t`, `native_affiliates_opt_in=f`. PostgreSQL 14 integration tests also verified the response bytes, partial writes, duplicate-parameter rejection, and missing-cookie rejection.
- Selecting Minecraft from Game on `cbac00d0` (`psn-minecraft-cbac-game-column.png`) again opened `NPUB31419/USRDIR/EBOOT.BIN` and tore down the old RSX context. The executable window still reported `vsh.self` after the black screen, and the log showed no `exitspawn` call. The missing `act.dat` and the `sys_npdrm_check_ekc` stub were observed, but the cause of the stall remains unverified.
- Windows x64 `be759c06` follow-up, XMB 4.93, Kosmos: What's New showed Minecraft and GTA V with native `NEW` labels (`psn-be759c06-whats-new-opened.png`). Selecting the Minecraft *Our Pick* tile opened its HTTPS information page in the PS3 browser (`psn-be759c06-whats-new-minecraft-page.png`). Starting the installed `NPUB31419` from Game separately returned `80010002` (`psn-current-resume.png`). RPCS3 logged `sys_process_spawns_a_self2` and then `sys_process_wait_for_child2` on the same `ScePafJob` thread; both are stubs that return `CELL_OK` without writing outputs. This trace does not isolate the origin of `80010002`.
- On an isolated Windows runtime with firmware 4.93 and [RPCS3 PR #19444's CI build](https://github.com/RPCS3/rpcs3/actions/runs/36255119682) (`dd493b89`), selecting Minecraft in Game created a child process with `/dev_hdd0/game/NPUB31419/USRDIR/EBOOT.BIN` as its first argument. VSH waited on that child's PID. The child then attempted to execute address `0x0` immediately after starting HLE `libsysutil.sprx` (`psn-upstream-minecraft-result.png`). [Experimental commit `e7fa88b81`](https://github.com/kkerneldev/rpcs3/commit/e7fa88b81) looks up cellSysutil's HLE entry points in the active process's function table. This change needs a live retest.
- Forcing firmware `libsysutil.sprx` in the isolated runtime let Minecraft initialize its SPU threads and check its trial-upgrade license. That check returned `SCE_NP_DRM_ERROR_LICENSE_NOT_FOUND`; the test profile had no full license. The game later failed to lock a mutex (`CELL_ESRCH`) on its options-load thread and crashed reading `0x2c` (`psn-upstream-lle-minecraft-result.png`). No playable session or full-license launch was verified.
- On Windows x64, [Reborn `192c8c6e9`](https://github.com/kkerneldev/rpcs3/commit/192c8c6e9) launched Minecraft `NPUB31419` from XMB 4.93 Game in an isolated offline runtime, using profile `00000001` and keyboard input. PID `86340` kept the Vulkan window. The log records the selected EBOOT at `0:00:49.527868`, per-game configuration at `0:00:49.981939`, boot directory `/dev_hdd0/game/NPUB31419/` at `0:00:50.127851`, window reuse at `0:00:50.263265`, and a successful 7,539-byte read of `PS3ProductCodes.bin` at `0:01:02.885161`. The earlier local build looked for that file under `/dev_hdd0/game/module/` and failed. The fixed build reached the trial main menu (`psn-handoff-final-minecraft-current.png`) and rendered a playable trial world (`psn-handoff-final-minecraft-world-select.png`). All 175 local RPCS3 tests passed. The test EXE SHA-256 was `0400e9a7395ef18d52d07e880807f59b741a75231a57b5f33508b510aae97c09`. Full entitlement, USB DualShock 4 input in-game, and trophy unlock/sync remain unverified.
- The same EXE also launched Minecraft from the signed-in Reborn XMB (`psn-handoff-network-column2.png`). XMB displayed Kernel while RPCS3 retained the command-line user `00000002` (Kosmos) for the game. The existing Trial Upgrade RAP worked through the normal NPDRM path: the game offered **Continue playing offline**, entered the tutorial, and wrote trophy IDs `2` and `1` to the game's `TROPUSR.DAT` under `00000002`. The game logged `sceNpTrophyUnlockTrophy` at `0:05:40.412903` and `0:05:49.130612`; `psn-handoff-network-pause.png` shows the bronze **Taking Inventory** notification and **Save Game**. The process exited normally at `0:06:27.718605`. XMB used DNS `192.168.1.254`; Minecraft loaded the game's config and global DNS `8.8.8.8`. This was a keyboard run and does not establish that VSH and the game use the same account or that server sync succeeded.
- After explicitly signing into Kosmos in VSH, **Trophy Collection → Sync with Server** read and updated `/dev_hdd0/home/00000002/trophy/_TROPSYS_/TROPSYS.DAT` at `0:01:48`–`0:01:49` and displayed `Sync operation completed.` (`psn-handoff-sync-kosmos-result.png`). This time the XMB profile matched the game profile. The sync trace did not show a read of `NPWR05636_00/TROPUSR.DAT`, nginx recorded no `POST /trophy/sec/sync_trophies`, and PostgreSQL still had zero unlocks for `NPWR05636_00`.
- On Windows x64 [Reborn `0cc5af692`](https://github.com/kkerneldev/rpcs3/commit/0cc5af692), Kosmos launched Minecraft from Game, used the keyboard PS binding to open RPCS3's menu, and selected **Exit Game**. RPCS3 restarted VSH and kept PID `51144` and Vulkan window `26674310`. A second Game → Minecraft launch used the same process and window, with the per-game configuration and XMB DNS `192.168.1.254`. **Play Game** reported that PSN was offline (`psn-return-xmb-second-play.png`). After **Continue playing offline**, the world list was still loading when the window was closed at log time `0:15:19.839224`; the process exited. The USB DualShock 4 was detected on port 2, but this run used keyboard input and did not reach a world. Native in-game XMB, game-side PSN authentication, and trophy upload remain unverified.
- In a separate copy of the runtime, XMB launched Minecraft with `libsysutil_np_trophy.sprx:lle`. The loader reported that module loaded at `0:04:39.304085`; `trophy_init_thread` then called the HLE `cellSysutilPacketBegin`, `cellSysutilPacketEnd`, and CXML stubs (`psn-lle-trophy-firmware-only.log`). A direct game launch with both `libsysutil.sprx:lle` and `libsysutil_np_trophy.sprx:lle` reached `sys_mutex_create`, which returned `CELL_ESRCH` 53 times before shutdown (`psn-lle-trophy-dual-module.log`). These runs did not verify a firmware trophy registration or an upload. The direct-launch run did not have a live VSH; it does not establish whether the same IPC call works with VSH running.
- [Windows CI `49143859989`](https://github.com/kkerneldev/rpcs3/actions/runs/49143859989) passed for experimental `xmb-process-compat` commit [`b29268494`](https://github.com/kkerneldev/rpcs3/commit/b29268494). That run did not include the local child-process cleanup, PRX policy, and RSX unmap changes.
- The experimental Windows x64 build with those local changes compiled with LLVM 22.1.8 and passed 150/150 tests. EXE SHA-256: `FEC7F37EFD6F23A2B216053828F7F1D02032D6C79521AB2FEBD5D388B92712E6`. In the isolated offline profile `00000001`, XMB → Game → Minecraft created a child process (`sys_process_wait_for_child2` at `0:00:55.581423`) and the child allocated an RSX context. The child main thread then hit an unmapped read at `0x2c` before the game menu (`0:01:06.329081` in `psn-multiprocess-final.log`). A preceding local build reproduced the same read (`psn-multiprocess-preview.log`). A direct launch with `PPU Decoder: Interpreter (static)` on the same build and profile also hit the same unmapped read at guest PC `0x0104aea4` (`0:00:17.437719` in `psn-multiprocess-direct-static.log`), so reproducing the read does not require VSH or an RSX context switch. The isolated profile lacked the Trial Upgrade RAP; these runs only tested the trial launch path. Native PS overlay, normal child exit and relaunch, and game-side PSN authentication remain unverified.
- Direct launch with the LLVM PPU decoder reproduced the `0x2c` read at guest PC `0x01022dd4`, about 1 ms after `cellSaveDataUserAutoLoad` started (`psn-multiprocess-direct-llvm.log`). Moving `NPUB31419-OPTIONS` out of the isolated profile and relaunching reproduced the same read (`psn-multiprocess-direct-no-options.log`); the original options directory was restored. The existing options contents and the PPU decoder choice are not required to reproduce the crash.
- A control run changed the executable to stable Reborn `0cc5af692` with the same isolated runtime, restored options directory, game files, profile, and LLVM boot configuration. It read both `OPTVER` and `OPTDATA`, accepted keyboard input, and reached the trial main menu (`psn-process-stable-control-title.png`). The exact regression within the experimental branch remains unidentified.
- Experimental RPCS3 commit `9981d2217` fixes an LV2 shared-memory regression found in the same direct Minecraft launch. The game opens the MIO key with flags `0x200`; the old implementation passed a process-sharing constant as the creation policy and returned `CELL_EINVAL`. With the corrected open-only policy, the same launch acquires the MIO memory and passes `cellAudioInit`. It still hits the `0x2c` read after `cellAudioPortOpen` fails to allocate `0x10000` bytes from an empty container (`psn-multiprocess-shm-only.log`). The Windows x64 build passed 150/150 tests.
- Experimental RPCS3 commit `3805617c3` allocates the audio port from the current LV2 process's memory container. The Windows x64 test build passed 150/150 tests. In a direct LLVM launch on the same isolated profile, Minecraft opened and started audio port 0, read `OPTVER` and `OPTDATA`, and reached the trial main menu without the `0x2c` crash (`psn-multiprocess-audio-direct.log`, `psn-process-audio-direct.png`). This run did not test the XMB child path.
- The same build also passed the offline XMB 4.93 → Game → Minecraft trial launch with the static PPU interpreter. VSH waited on child `0x10b5800`; the child mapped MIO shared memory, started audio port 0, and read both options files. Keyboard input entered the tutorial world and opened Minecraft's pause menu in the same host window (PID `230312`, `psn-multiprocess-audio-child.log` and `psn-process-audio-child-world.png`). Pressing the keyboard PS mapping in the world and in the pause menu did not open the native overlay. One USB DualShock 4 was detected; physical input and game-side PSN were not tested in this offline run.
- In a separate portable copy of the licensed runtime, the same executable booted XMB 4.93 and launched full Minecraft from Game after selecting Kosmos. The main menu showed Minecraft Store, the offline world list loaded, and the saved Tutorial opened. Keyboard Triangle opened the populated inventory (PID `58052`, HWND `12452814`, `psn-process-audio-full-title.png`, `psn-process-audio-full-offline.png`, `psn-process-audio-full-inventory.png`). The in-game offline prompt was expected for this configuration; no live PSN or trophy upload was tested.
- In the full game, the keyboard PS mapping left the game visible; Start then opened Minecraft's own pause menu (`psn-process-audio-full-ps.png`, `psn-process-audio-full-pause.png`). In the earlier trial log, VSH called the HID master and focus syscalls (still stubs) but did not call `sys_hid_manager_add_hot_key_observer`. Registering a queue in syscall 506 alone would therefore not cover the observed boot path.
- The experimental runtime omitted `RPCS3.log` on its first launch when the portable copy had no `log` directory. An isolated `--headless --version` control exited successfully while reporting that both log files could not be opened. With experimental RPCS3 commit `180ff342b`, the same command in a fresh copy created a 746-byte `log/RPCS3.log` with no stderr; Release x64 built and passed 150/150 tests. The stable branch already creates the directory in `6307b3fe7`.
- With the Reborn network settings enabled, the rebuilt experimental runtime again launched full Minecraft from XMB on Kosmos (PID `151644`, HWND `16461574`). VSH still displayed `Signing in…` before launch; no authenticated VSH session was confirmed. The child called HLE `sceNpInit`, started audio port 0, and reported that it was not signed in. Selecting `Connect to PSN` called HLE `cellNetCtlNetStartDialogLoadAsync` and `UnloadAsync`; the game returned to its main menu with no sign-in UI. The HLE unload result only checks IP acquisition, not PSN authentication (`psn-multiprocess-full-network.log`, `psn-process-network-signin-check.png`, `psn-process-network-minecraft-play.png`, `psn-process-network-minecraft-connect.png`).
- On Windows x64, [experimental RPCS3 `905f37181`](https://github.com/kkerneldev/rpcs3/commit/905f37181) let VSH create sysutil shared memory instead of getting `CELL_EEXIST` from an emulator-created object (`psn-xmb-begin-branch-live.log`). With local HID changes, all five patches enabled, and `libsysutil.sprx:lle`, VSH created IPC key `0x8006010000000010` at `0:01:12.999915`; full Minecraft opened it and the shared sysutil mutexes at `0:01:13.913713` and later (`psn-xmb-sysutil-shm-live.log`, PID `151288`). At `0:01:59.928779`, keyboard PS reached `BeginInGameXMB`. VSH grabbed HID focus, passed the IPC call at `0xd9c74` with `r3=0`, and created `ScePafJob`. Three VSH event ports returned `CELL_ENOTCONN` during this transition. Minecraft remained visible and `xmb_ingame.sprx` was not observed. Release x64 passed 150/150 tests; opening and closing the overlay remain unverified.
- In the Release x64 follow-up with [RPCS3 `b786d5b39`](https://github.com/kkerneldev/rpcs3/commit/b786d5b39) and local HID/process changes, `0xFEF` ran under VSH context `0x55555551` and sent user-command event `0x80` at `0:02:25.640011`. The same context had already timed out twice on RSX semaphore `0x60000030`. The trace contains no `0x102` or `0xFEC` for that context; the original VSH context `0x55555550` and Minecraft context `0x55555552` both issued flips. In one Windows process (PID `96600`, HWND `25559918`), Kosmos launched Minecraft from Game. Tutorial reached `Finalizing…` before PS. Keyboard PS reached VSH `0xd9c74` with `r3=0` and `ScePafJob` at `0xd90d8`, but `0x43379c` continued returning `CELL_ETIMEDOUT`; the screen stayed in Minecraft and the trace did not show `xmb_ingame.sprx` (`psn-xmb-rsx-command-live.log`, `psn-xmb-rsx-command-before-ps.png`, `psn-xmb-rsx-command-after-ps.png`). Release x64 passed 150/150 tests. The user-command fix is verified; opening and closing the overlay over a running world remain unverified.
- Local process teardown checks (Windows Release x64, 150/150 tests): PID `37024` mapped the VSH microphone buffer and then mapped the RSX device at the same guest address `0x40000000` in Minecraft's separate VM. Allowing shared mmapper backing to outlive one VM did not prevent `External memory usage` in that run. In PID `93620`, with local teardown handling for the RSX device block, VSH trapped before Minecraft started. For IPC `0x8005911010000000`, the `0x8200` request completed first, and `sys_mmapper_allocate_shared_memory_from_container_ext` returned `CELL_EEXIST`. The same IPC allocation remained charged to container `0x3f000003` at handoff; destruction returned `CELL_EBUSY`, and the replacement allocation returned `CELL_ENOMEM`. PID `37024` had the opposite order and successfully freed both handles. On closing PID `93620`, the stack reached `vk::texture_cache::destroy` and failed in `VirtualProtect` at `0xc2bf9000`. Because that run did not start Minecraft, it does not verify teardown of the game's RSX device mapping (`psn-xmb-vm-teardown-close.log`, `psn-xmb-vm-rsx-teardown-trap.log`, `psn-xmb-vm-rsx-teardown-close.log`).
- On the same run, Trophy Collection opened and displayed the empty-state message (`psn-be759c06-trophy-collection.png`). RPCS3 read Kosmos's 384-byte `_TROPSYS_/TROPSYS.DAT` but did not open `NPWR05636_00` during that screen's load, even though the game had previously created `TROPCONF.SFM` and `TROPUSR.DAT` there. This confirms access to the protected system file, but not display of an earned trophy, upload, or comparison. The [Sony manual](https://manuals.playstation.net/document/en/ps3/current/trophy/trophy.html) specifies game completion rates, individual trophy images, and automatic sync from Trophy Collection and Compare Trophies.
- Kosmos opened **Compare Trophies** from Kernel's Friends profile (`psn-be759c06-compare-selected.png`). The VPS returned HTTP 200 for `get_modified_title_privacy`, both `get_multi_user_info_privacy` requests, and both `get_title_list_privacy` requests. XMB showed the empty-state message (`psn-be759c06-compare-result.png`); PostgreSQL contained zero unlocks for each account. Kernel's selected avatar was visible on the Friends tile, but the full card showed the default image. Its `ScePafJob` called `sys_fs_open` on the HTTPS URL for `A2118_m.png` and received `CELL_ENOENT`.
- A repeat under Kosmos on `52096cbb` reached the same black screen (`psn-rsx-baseline-after-launch.png`). The log recorded context destruction at `0:01:04.718402`, followed at `0:01:04.721248` by an RSX read of unmapped `0x60100040` and an emulation freeze. CDB showed the faulting instruction reading the FIFO control pointer at offset `+0x40` (`psn-rsx-fault-disassembly.txt`). RPCS3 commit `72bd32f1a` clears the device-running flag before the RSX task acknowledges teardown, so the restarted task waits for a new channel. `emucore` built locally in Release x64; XMB launch on the patched executable is still pending.
- Windows CI `49097224820` passed. Its `72bd32f1a` archive matched GitHub's SHA-256 `cf77fd8ca85416af3a8dd8157851bc616a7bc3953e4bf0884d75c58ebab0d0b1`; extracted `rpcs3.exe` SHA-256 was `a4accf8527953df87ea8cd3019d52e8be54f88c297ac79228262fb41118990e9`. With Kosmos and keyboard input, Game → Minecraft destroyed the old RSX context at `0:01:02.024632` and allocated a new one at `0:01:02.113005` without the unmapped FIFO read. XMB still went black (`psn-rsx72-post-launch.png`). GDB found the main PPU at syscall instruction `0x41484`, matching the last `sys_rsx_context_iomap` call in the log. `sys_rsx_context_free` explicitly unlocks its `eng_lock`, whose destructor also unlocked it. RPCS3 `be759c06b` makes that release idempotent; Windows CI `49101020818` is needed to verify the next launch.
- The deployed Linux binary SHA-256 was `c177d498fd0229a1855cecb007cbd946c177fa753c83d121fe7c2502a690eddd`. `go test ./internal/compat` and the full `internal/server` test binary against isolated PostgreSQL 14 passed, including the CAM wire fields and password-session checks.
- Avatar: the XMB catalog requested `/avatar_m/WWS_A/A2117_m.png` from `static-resource.np.community.playstation.net`; HTTPS returned a 160×160 PNG matching Miles Morales in the picker. Kosmos selected it and confirmed on XMB 4.93 (`psn-avatar2117-after-cross.png`). At `10:03:35 UTC`, `POST /basic_update/sec/update_self_profile` returned HTTP 200 (380 bytes); XMB displayed `Update completed.` (`psn-avatar2117-save.png`). PostgreSQL recorded `native_avatar_id=2117`. Reopening Avatar displayed Miles Morales in the current-avatar slot (`psn-avatar2117-reopened.png`). PostgreSQL 14 integration tests also verified the public profile URL and rejection of unknown IDs and modified tickets. The server currently supports only the verified stock ID `2117`.
- Avatar follow-up: the single-ID allowlist rejected other stock picks with HTTP 400. Sony's CDN returned PNGs for IDs `1–40`, `2000–2013`, and `2114–2119`. After deploying `a356e00`, Kernel saved `2118` from the picker (`psn-avatar-post-deploy-save.png`), then reopened Avatar and saw it in the current slot (`psn-avatar-post-deploy-reread.png`). The update returned HTTP 200 and PostgreSQL recorded Kernel `2118`, Kosmos `2117`. Other stock IDs and premium avatars still need catalog verification.
- Kernel's own profile failed with `80010516`; the preceding syscall 861 returned `80010508`. The profile had a zero-byte `_TROPSYS_/TROPSYS.DAT` and no `PARAM.PFD`. Moving that empty file aside and selecting **Sync with Server** created a 384-byte `TROPSYS.DAT` and a 32,768-byte `PARAM.PFD` (`psn-kernel-trophy-recreated.png`). Kernel's own profile then opened and showed level 1 and zero trophies (`psn-kernel-profile-after-sync.png`). The launcher commit `55444f0` preserves and moves only that legacy placeholder before opening XMB. This recovery does not verify a real unlock upload.
- The experimental game-XMB executable (`rpcs3-local-xmb-mutex-rsx.exe`, PID `34068`) signed into Kosmos and reproduced `80022D1A` on **Trophy Collection → Sync with Server**. The trace logged `Unimplemented syscall sys_ss_protected_file_db` during that action; the experimental syscall table still used `NULL_FUNC` for 861 while `psn-reborn` used the PFDB handler from `cbac00d03`. `TROPSYS.DAT` was zero bytes, no `PARAM.PFD` was present, and PostgreSQL had zero Minecraft unlocks. The original `TROPUSR.DAT` was 19,664 bytes (SHA-256 `64323cce42743cb2b9d1115c71b7d058adbbfa2697e80ce5707dd50a085f6f1d`). After normal shutdown, only the empty system file was moved aside using the launcher's recovery condition. Evidence: `psn-acceptance-trophy-baseline-34068.png`, `psn-acceptance-trophy-baseline-34068.log`.
- The stable control (PID `27900`) recreated the 384-byte `TROPSYS.DAT` and 32,768-byte `PARAM.PFD`, and showed `Sync operation completed.` Reading the existing Minecraft `TROPUSR.DAT` independently found eight unlocked entries (IDs `1, 2, 3, 4, 5, 7, 13, 18` of 94). Trophy Collection nevertheless displayed `There are no trophies.` nginx recorded `POST /trophy/sec/get_modified_title_privacy` HTTP 200, and PostgreSQL still had zero Minecraft unlocks. System PFDB recovery and game trophy registration are distinct acceptance steps. Evidence: `psn-trophy-stable-sync-27900.png`, `psn-trophy-stable-collection-27900.png`.
- The experimental Windows Release x64 build with syscall 861 restored ([`b11f896e2`](https://github.com/kkerneldev/rpcs3/commit/b11f896e2)) passed 150/150 tests. On Kosmos, PID `23728` reopened the system index created by the stable control and showed `Sync operation completed.` (`psn-trophy-pfdb-sync-23728.png`). The VPS recorded `get_modified_title_privacy` HTTP 200 at `04:59:29 UTC`, no unlock upload, and zero Minecraft unlocks in PostgreSQL. This verifies reuse of the protected system index across builds; the game's registration and upload still require a live test.
- After restarting RPCS3 with the normal `xmb-network-probe.yml` configuration, Kernel's Friends tile showed Kosmos with Miles Morales (`psn-avatar2117-kernel-tile.png`). `get_profile` returned HTTP 200 (380 bytes) at `10:05:35 UTC`. Kernel's `friendim/avatar/Kosmos.png` SHA-256 matched the CDN PNG: `ce8a496936e89bf25a1ed4d956832d97f07539f572aa2843a93ec55f33025eed`. The separate full Profile card still showed the default icon on two opens (`psn-avatar2117-kernel-profile-reopen.png`).

### 2026-12-13: RSX display semaphore probe

- Kosmos launched Minecraft from Game in PID `90524`. The original VSH context `0x55555550` acquired the device semaphore with expected value `0` and flipped. The replacement VSH context `0x55555551` also started with `0` and issued a FIFO release of `1` at `0:01:11.270534`. Its next acquire expected `0` and saw `1`; a later acquire at the same address timed out. The trace showed no display queue (`0x103`) or flip (`0x102`/`0xFEC`) in that context. The two aliases share backing: Minecraft context `0x55555552` saw `1` at its alias, then queued buffers and flipped. Its display semaphore release requested `0` after queueing; the existing emulation writes `1` instead. The trace identifies the writer of `1` but does not establish what hardware clears it for VSH. The address guard accepted this semaphore in both processes: VSH label `0x60300000`, device `0x60000000`; Minecraft label `0x40300000`, device `0x40000000`.
- Minecraft reached its Terms of Use screen. Keyboard PS did not bring up the overlay there; no world was loaded. Host window close completed after `All threads have been stopped` and `Objects cleared` with the local VM teardown changes. This is one successful shutdown with the Minecraft RSX device mapped; the earlier Vulkan failure during VSH shutdown remains open (`psn-xmb-rsx-semaphore-live.log`, `psn-xmb-rsx-semaphore-close.log`).
- Source history: [`9f7382db7`](https://github.com/kkerneldev/rpcs3/commit/9f7382db7) carried the existing startup write of `1` to the per-process device address. [`33b3162a7`](https://github.com/kkerneldev/rpcs3/commit/33b3162a7) disabled that write. The live VSH starts by acquiring `0`, so restoring the unconditional startup write would leave that first wait unsatisfied. VSH had already called `sys_rsx_attribute(0x205, 1, 2, 0, 0)` at `0:01:11.134059`, before the replacement context's first acquire and release. The emulator currently acknowledges that call without changing display state. The order alone does not establish that `0x205` resets the semaphore.

### RePSN Windows client: in-game XMB comparison

User-provided reference recording `20261214-0835-13.5149479.mp4` (local, 78 s): Minecraft launches from **Game** and reaches its title screen at `00:35`. The PS system menu (`Quit Game`, `Controller Settings`, power options) overlays the still-visible Minecraft screen at `00:37`; it closes by `00:44`. The separate, navigable in-game XMB opens at `00:45`, including **Game** and **Network**, with `Back to Game Screen` shown at `00:47`. XMB **Quit Game** opens its confirmation at `00:55`; the recording ends at `Please wait…`. This is visual evidence of both native PS menus and the translucent game backdrop. It does not show closing the full XMB to resume a loaded world or completing Quit Game.

Evidence: local installed `RePSN/client/RePSN.exe`, SHA-256 `ca3a8ab816afd0d2f1419b18d8d2746764505f551c156d6bb0cdf119039ad861`, and local `RePSN/Data/log/RPCS3.log`. Addresses below are PE RVAs from the executable's COFF symbols and x64 disassembly.

- **Separate Windows processes, one visible window.** `vsh_child_spawn` (`0x038fc320`) calls `repsn::host_child::spawn` (`0x03467910`), which creates a `Local\RePSNChild_<pid>_<counter>` shared mapping and calls `CreateProcessW` (`0x03468ce3`). The game window can be embedded in the VSH window. RePSN also has a `REPSN_SINGLE_PROCESS` switch, but this child IPC path does not establish overlay support with that switch enabled.
- **PS goes through the firmware's input path.** `pad_thread` calls `repsn::child_on_ps_button` (`0x03465cc0`), which increments the shared request counter at offset `0x18`. The VSH pad filter (`0x038c6d20`) calls `vsh_hid_inject_ps` and exposes a timed PS press through its pad data. Separately, `vsh_sysutil_connect` (`0x038fdb30`) checks the expected guest code, then writes the guest game PID into VSH memory. Its call sites are child spawn and wait. VSH HID grab/release call `set_menu_open(true/false)`; it publishes menu state at shared offset `0x1c`, with focus returned to the existing game window on close. The client has a distinct RPCS3 home-menu fallback if VSH does not open the overlay.
- **Display composition.** `sys_rsx_attribute` (`0x038e3120`) sets `g_rsx_vsh_system_plane` for `0x205` with `a2=1, a3=1` and clears it for other `0x205` arguments. The game publishes frames via shared memory, and the VSH Vulkan presenter has a `vsh_plane_over_pass` (`0x040290c0`). Code has an explicit fallback that keeps the game window visible when a game frame is unavailable, and requests a game swapchain rebuild after close. The local VSH log records the system-plane transition at `0:00:20.199881` (line 26569) and presents plane buffer 7 at `0:00:20.722931` (line 30552) with `host_frame_available=0`. This verifies plane activation in that trace, not compositing over a live game or a return to its world.
- **RSX distinction.** The same RePSN host log contains an acquire timeout at `0:00:19.965483` (line 23800): `0x60000030`, expected `0`, actual `1`. Plane activation followed about 234 ms later. Therefore that timeout alone does not rule out XMB activation. RePSN's `0x205` handler toggles a render flag; it does not clear the semaphore. Its `nv406e::semaphore_release` (`0x03f048c0`) retains the `0`-to-`1` substitution on the display semaphore. For nonzero releases under VSH auth ID `0x10700005ff000001`, guarded by an additional flag, it sets a pending byte at `0x03f0497d`. `rsx::display_engine::post_vblank_event` consumes that byte at `0x03a04b7e` and writes `0` to the device semaphore at `0x03a04ba2`, before dispatching vblank callbacks. This write is display-semaphore timing, independent of issuing a flip event. RePSN's separate-process results do not verify a fix for Reborn's shared RSX context scheduling.
- A later installed-client trace records the live game backdrop: host `In-game XMB shown` at `0:15:58.892429`, a VSH render target with DMA `0xcafe011f`, offset `0x500000`, pitch `0x2000`, and size `1920x1080`, then `composited game behind the XMB plane 1280x1080` at `0:15:58.991928`. Host `In-game XMB closed` at `0:16:05.980115` precedes a second open. `RPCS3_game.log` records the child restoring its window, rebuilding its swapchain, and publishing further frames after close. The second open proceeds through `CELL_SYSUTIL_REQUEST_EXITGAME` and child exit code `0` at host time `0:16:21.041298`. The logs verify composition and continued game rendering across a close; the recording still does not demonstrate returning to a loaded world.
- The RePSN Vulkan pass constructor at `0x04028c10` loads its fragment shader at `0x04fe02e8`. The shader multiplies sampled RGBA by a plane-opacity uniform (default `0.8`). Constants at `0x04fdc0c0` configure Vulkan blend factors `ONE` and `ONE_MINUS_SRC_ALPHA` with `ADD` for both color and alpha, consistent with premultiplied-alpha composition.
- **Reborn single-process vblank probe (PID `12904`).** Release x64 passed 150/150 tests. Selecting Minecraft from **Game** caused VSH to allocate `0x500000` bytes of local RSX memory, then context `0x55555551` logged five vblank releases of `0x60000030` between `0:01:32.290078` and `0:01:32.423241`. Minecraft reached `cellGameContentPermit` for `NPUB31419`. At `0:01:33.934756`, VSH's RSX thread stopped at `get_color_surface_addresses`: `rsx::get_address(offset=0x0, location=0xcafe011f): Invalid location!`. This is the same DMA object seen in the RePSN plane trace. The probe changed semaphore timing without synthesizing flip events. The screen went black during handoff, before an in-game PS test.
- **Reborn system-plane DMA retry (PID `95932`, [`d865a1953`](https://github.com/kkerneldev/rpcs3/commit/d865a1953)).** Release x64 passed 150/150 tests. **Game** launched Minecraft through Mojang and visible Terms of Use without the previous DMA fault. VSH context `0x55555551` ran FIFO commands until a semaphore acquire was interrupted by the FIFO switch (`0:01:11.023888`). After that, Minecraft context `0x55555552` performed real flips and both contexts continued receiving vblank. Backspace at `0:01:58` reached VSH's `0x205(1,1)`, `0xd9c74`, and `ScePafJob` at `0xd90d8`. The game still flipped, but the trace recorded no further VSH FIFO execution, no VSH flip, and no `xmb_ingame.sprx` load. The screenshot still showed Minecraft's Terms of Use. This verifies the handoff fix, while FIFO service and on-screen composition during PS remain open.
- **Reborn FIFO register trace (PID `191144`).** Release x64 passed 150/150 tests. After **Game** launched Minecraft, the RSX switch interrupted a VSH semaphore acquire at `0:01:14.593889`. After short PS at `0:01:47.021400`, all 60 vblank samples for VSH context `0x55555551` showed `GET=0x3558`, `PUT=0x10a0`, `REF=0xffffffff`, while Minecraft continued submitting flips on `0x55555552`. The short and long PS screenshots both showed Minecraft's Terms of Use with no visible XMB. Keyboard input still worked afterward; **Play Tutorial** reached `Initializing server / Finalizing…`, without entering the world. The preceding DMA retry (PID `95932`) closed via the window and logged `All threads have been stopped` and `Objects cleared`; this confirms window shutdown for that run only.
- **Reborn forced FIFO selection (PID `79952`).** Release x64 passed 150/150 tests. After short PS, `0x205(1,1)` selected VSH context `0x55555551` at `0:01:56.798727` (`GET=0x4b28`, `PUT=0x10a0`). All 60 following vblank samples showed `GET=PUT=0x1000`. The firmware's PAF job reached `0xd90d8`, and the VSH main thread still returned `CELL_ETIMEDOUT` from the receive path at `0x43379c`. The local port for that wait was connected at startup; the game's sysutil IPC queue was also created and connected. There was no VSH flip or `xmb_ingame.sprx` load after PS. The screen remained on Minecraft's Terms of Use; exclusive VSH selection also interrupted Minecraft flips. No flip events were injected. Closing the window stopped all threads, then reproduced the Vulkan cache teardown failure: `VirtualProtect` received guest address `0xc2bf9000` on the main thread.
- **Reborn HID and event trace (PID `104560`).** Release x64 passed 150/150 tests. The last VSH `_gcm_intr_thread_system` send through `0x42fe24` to local port `0xe0d5c00` occurred at `0:02:02.130801`, just before RSX switched to Minecraft. At `0:02:29.398028` short PS reached the firmware HID grab syscall at `0x005d70cc`, then `0x205(1,1)` and sysutil events `0x121` and `0x131`. Both sends to the game's connected port `0xe0dab00` returned without error; three observer ports returned `CELL_ENOTCONN`. At `0x000d90e8` the PAF job kept reading `-1` from `0x7366c8` via `0x42fd9c`, even after the VSH FIFO was selected and reached `GET=PUT=0x1000`. There was no further send to `0xe0d5c00`, VSH flip or `xmb_ingame.sprx` load. Closing the window stopped all threads. With the experimental discard of guest page protections during Vulkan teardown, the failure moved from `VirtualProtect` to `vk::as_rtt` during texture cache destruction, where a locked cache section accessed its render target after the render target store had already been destroyed.
- **Reborn Vulkan shutdown (PID `66008`).** Release x64 passed 150/150 tests. With texture cache destruction moved before render target destruction, Minecraft launched from **Game**, short PS still left the VSH FIFO at `GET=PUT=0x1000`, and closing the window logged `All threads have been stopped` followed by `Objects cleared`. The process exited within the 20-second wait, with neither prior Vulkan teardown failure in the log. This run verifies the shutdown path after handoff and PS; it does not establish overlay rendering.
- **Reborn inactive FIFO reset (PID `157572`, RPCS3 `f0489125f`).** Release x64 passed 150/150 tests. The live probe included an experimental context selector. Short PS selected VSH at `GET=0x1000, PUT=0x10a0`; after one display-semaphore timeout, VSH produced a real `0xFEF` command and event `0x80` at `0:01:13.252078`–`0:01:13.252119`. `_gcm_intr_thread_system` sent to `0xe0d5c00`, and VSH loaded `xmb_ingame.sprx` at `0:01:13.317063`. The screen was black while VSH owned the FIFO. A second PS unloaded the module and released HID focus; Minecraft resumed real `0x103`/`0xFEC` events in the same PID. Window close logged `Objects cleared` and returned exit code `0`. This probe reached Minecraft's menus; **Back to Game Screen** and return to a loaded world were not exercised.

### 2026-12-14: Vulkan in-game XMB presentation probe

- Release x64 passed 150/150 tests. In PID `195096`, **Game** launched full Minecraft. Short keyboard PS selected VSH FIFO `0x55555551` with `GET=0x1000`, `PUT=0x10a0`. After a display semaphore timeout at `0:01:40.079872`, VSH issued `0xFEF` and event `0x80`, then loaded `xmb_ingame.sprx` at `0:01:40.163847`. The local Vulkan probe kept Minecraft's last frame visible in `psn-system-plane-ps.png`, but no XMB menu appeared. The game was still on its startup screens.
- A second short PS unloaded the module, released HID focus and selected Minecraft FIFO `0x55555552`. Real `0xFEC` events resumed at `0:02:43.065824` in the same PID, and Minecraft reached its Terms of Use screen. Closing the host window logged `All threads have been stopped` and `Objects cleared` (`psn-system-plane-first-live.log`). **Back to Game Screen** and return to a loaded world remain unverified.
- The next Release x64 probe also passed 150/150 tests. In PID `5912`, Vulkan read the actual VSH render target (`0xc0500000`, pitch `0x1400`, 1280×1080) and drew native XMB over Minecraft's last frame. The Terms of Use capture `psn-plane-restart-play.png` shows **Back to Game Screen**. Text and icons have visible rectangular artifacts. A second keyboard PS closed XMB, released HID focus, and let the same game accept keyboard input. An 850 ms PS hold also opened XMB over the Minecraft loading screen. Minecraft remained on `Initializing server / Finalizing…`; no loaded world or physical DualShock 4 input was verified. During this run RPCS3's DualShock 4 enumerator found zero devices.
- Release x64 PID `8948` tested premultiplying the system plane's RGB by its sampled alpha. The rectangular artifacts remained (`psn-plane-alpha-overlay.png`); the shader change was dropped. The PS action labelled **Back to Game Screen** returned keyboard input to the game: Cross accepted Terms of Use and opened the autosave notice. With `libsysutil.sprx:lle`, the save list was empty, a new Tutorial stayed at `Finalizing…`, and RPCS3 shut down with exit code 0 (`psn-plane-alpha-live.log`).
- The same binary without forced `libsysutil.sprx:lle` (PID `6648`) listed and loaded the existing Kosmos Tutorial from Game. Keyboard Triangle opened the inventory in the world (`psn-plane-hle-world-now.png`, `psn-plane-hle-world-inventory.png`). Both 115 ms and 850 ms PS presses left the world visible without native XMB; after handoff the log contains no new `0x205` enable or `xmb_ingame.sprx` load. Window close showed the unresponsive dialog with the join thread still waiting on Minecraft's main PPU (`psn-plane-hle-live.log`); clean shutdown was not verified for this run.
- A Release x64 build (150/150 tests) kept firmware sysutil and routed game savedata calls through RPCS3. PID `17444`, HWND `2098540`, listed the existing Kosmos Tutorial and reached `Initializing server / Finalizing…`. Keyboard PS opened native XMB, Up moved the selection, and the PS action labelled **Back to Game Screen** closed XMB in the same window. The log recorded the actual `1280×1080` VSH system plane and `xmb_ingame.sprx` unload. The corrected Vulkan destination measured `1422×800` in the `1500×800` client, with 39 pixels on either side, both in Minecraft and with the XMB plane. Rectangles remain around XMB icons and text (`psn-wide-retest-back-option.png`); return to a loaded world and USB DualShock 4 input remain unverified.
- Experimental networking commits [`4fcd7bfa8`](https://github.com/kkerneldev/rpcs3/commit/4fcd7bfa8) and [`5dde5c77f`](https://github.com/kkerneldev/rpcs3/commit/5dde5c77f) brought up virtual Ethernet and DHCP, then let the firmware user picker finish loading with Internet enabled (150/150 tests). On PID `9664`, Up moved the highlight from Kosmos to Kernel and the local Kosmos profile opened the PSN column. Explicit PSN sign-in displayed `8001051D`; the same attempt logged VSH `SceNpAacWorker` calling `sys_ss_sec_hw_framework(0x5012)` and receiving that value. PID `17948`, the stable runtime with the same profile, showed the signed-in avatar and an accompanying `POST /nav/auth` HTTP 200 appeared in the server access log. Its Backspace action continued to open RPCS3's menu. Experimental PID `7828` with default library policy loaded Minecraft and responded to Cross, but Backspace did not open firmware XMB.
- With Internet enabled and `libsysutil.sprx:lle`, PID `18840` (HWND `3016826`) opened native XMB over the Minecraft startup screen. Right moved the selection and Backspace closed XMB; `xmb_ingame.sprx` unloaded, the game FIFO resumed, and Cross advanced from the autosave prompt to the main menu. The existing Tutorial save appeared but stayed at **Initializing server / Finalizing…** for over 90 seconds while game flips continued. Backspace opened XMB with **Back to Game Screen** at that screen too, then closed it and returned to the game FIFO (`0x55555552`). The world never appeared, and rectangles remained around XMB icons and text (`psn-lle-finalizing-overlay.png`). Minecraft reported it was offline during this run.
- The same binary, config and Tutorial save reproduced **Finalizing…** in PID `19296` after 95 seconds without any in-game PS input or `xmb_ingame.sprx` load. The user picker responded to Up and Minecraft responded to Cross before Tutorial loading. The `(4J) Server` PPU thread created during loading exited about 0.25 seconds later without creating `(4J) Post processing`; the earlier successful HLE run created that worker and reached the world. This identifies a point to compare in the logs; it does not establish why the server thread exited.
- PID `8484` reproduced **Finalizing…** with Internet enabled and the default library policy, without opening the in-game XMB. The user picker responded to Up, Minecraft read the existing Tutorial save through HLE, and `(4J) Server` again exited without starting the post-processing worker. Forcing `libsysutil.sprx:lle` is not required to reproduce the stall. Unlike the earlier successful offline run, this run called `sceNpMatching2Init2` during Tutorial loading; the effect of Internet state still needs an isolated comparison.
- PID `6164` used the same executable, Kosmos profile, Tutorial save, and configuration as PID `8484`, with only `Internet enabled` changed from `Connected` to `Disconnected`. The user picker responded to Up. During Tutorial loading `(4J) Server` created `(4J) Post processing`; the scene advanced from **Loading spawn area** to the world with HUD (`psn-hle-offline-stage-triangle.png`). Backspace did not display native in-game XMB under the default library policy. With that library policy, the network setting changed the observed outcome; the comparison does not establish that `sceNpMatching2Init2` causes the stall.
- Closing PID `6164` from the loaded world entered emulator shutdown, then timed out joining the game PPU main thread (`0x100402b`). The window showed **PS3 Game/Application Is Unresponsive**. The log was copied before terminating the process (`psn-hle-offline-6164.log`).
- PID `8004` added `libsysutil.sprx:lle` to the offline configuration from PID `6164`. The picker responded to Up and the game read the same 20,748,819-byte `GAMEDATA` through HLE. Minecraft called `sceNpMatching2Init2`, `(4J) Server` exited before spawning `(4J) Post processing`, and the screen still showed **Finalizing…** after 85 seconds (`psn-lle-offline-world.png`). Neither in-game PS input nor Internet connectivity is required to reproduce the stall with this library override.
- PID `7040` repeated the offline LLE test with a screenshot of the Tutorial load settings before confirming **Load**: **Online Game** was visibly unchecked and disabled (`psn-lle-options-load-settings.png`). The same Matching2 initialization and server thread exit followed, with **Finalizing…** still visible after 85 seconds (`psn-lle-options-result.png`). An enabled **Online Game** checkbox is not required to trigger this path.
- PID `8868` repeated the offline LLE test with `sceNp`, `sceNp2` and `cellNetCtl` tracing. `thread_autoload` called `sceNpMatching2Init2` and `sceNpManagerGetNpId`; no Matching2 context creation or start followed. `(4J) Server` exited about 207 ms after the NP ID call. The active HLE `sceNpManagerGetNpId` returns `SCE_NP_ERROR_OFFLINE` without writing the ID when PSN is offline. Backspace subsequently opened native XMB, Right selected **Network**, and **Back to Game Screen** returned to **Finalizing…** in the same PID/HWND. The rectangles remain visible (`psn-lle-np-trace-overlay-right.png`).
- PID `9032` repeated the network-enabled control with the standard library policy and the same trace channels. Both `cellNetCtlNetStartDialogLoadAsync` and `cellNetCtlNetStartDialogUnloadAsync` ran, unlike the offline LLE run, which logged only `LoadAsync`. **Online Game** was unchecked (`psn-hle-online-np-settings.png`); Matching2 init and the NP ID lookup still ran, and `(4J) Server` exited about 212 ms later. The screen stayed on **Finalizing…** (`psn-hle-online-np-result.png`). Missing `UnloadAsync` cannot explain the stall in both configurations.
- PID `13476` added `libnetctl.sprx:lle` to the offline `libsysutil.sprx:lle` configuration. The user picker responded to Up, the game loaded firmware `libnetctl.sprx`, and the native **An Ethernet cable is not connected** dialog appeared (`psn-lle-netctl-ready.png`). Circle dismissed the dialog, but the frame stayed black and neither Cross nor Backspace restored visible UI. The VSH logged `CELL_ENOTCONN` on three event ports during the dialog transition; their role in the black frame is unconfirmed. This configuration did not reach the Tutorial load screen.
- PID `10296` repeated that control with only `Internet enabled` switched to `Connected`. The picker responded to Up and Minecraft opened the native PSN sign-in dialog. Cross submitted the saved profile credentials; `SceNpAacWorker` called `sys_ss_sec_hw_framework(0x5012)` and the screen displayed `8001051D` (`psn-lle-netctl-online-signin-result.png`). Back dismissed the dialogs, but the frame remained black after Cross. Enabling the network changed the native dialog and did not restore the game screen after dismissal.
- The Release x64 plane-register probe passed 150/150 tests. In PID `20428`, HWND `4065242`, the user picker responded to Up, Kosmos launched the full game from XMB, and Backspace opened firmware XMB over Minecraft's Load tab. Right selected **Network**; **Back to Game Screen** returned to the Load tab, where Cross opened the Tutorial settings. Rectangles around icons and text were already visible over the Load tab (`psn-plane-registers-right.png`), independent of the later `Finalizing…` stall (`psn-plane-registers-load-late.png`). At first binding of DMA `0xcafe011f`, RSX reported `1280×1080`, pitch `0x1400`, `surface_format=0xa0a0148`, `color_mask=0x1010101`, `blend_enable=0x1`, `blend_src=0x10302`, `blend_dst=0x303`, `blend_equation=0x80068006` (`psn-plane-registers-20428.log`). These are initial guest register values; they do not establish the alpha values sampled by the Vulkan compositor or the state used for every draw.
- Alpha-only control: Release x64 passed 150/150 tests. PID `9004`, HWND `394292`, responded in the user picker and showed the native **Network** column over Minecraft's Load tab. The diagnostic compositor presented the sampled plane alpha as opaque grayscale (`psn-plane-alpha-only-control.png`). At client pixel `(450,322)`, inside the **Internet Browser** text rectangle but off the glyphs, it reported `0/255`. At `(610,320)`, just outside it, alpha was `210/255`. In PID `20428` both points were gray `157/255` before opening XMB, and `157/255` and `54/255` respectively after opening it, consistent with the captured alpha and the `0.8` opacity multiplier. The rectangular cutouts are present in the sampled plane alpha before final blending. The diagnostic shader was removed after the capture; it is not a rendering fix.
- Plane draw controls: Release x64 passed 150/150 tests. PID `7672`, HWND `2162706`, opened **Network** over **Load** and returned keyboard input to Minecraft, where Cross opened Tutorial settings. The trace captured plane draws with all four color channels enabled, alpha test disabled, and two RGB blend states (`0x8006` and `0x800b`). Both used alpha `ADD`, source `ONE`, destination `ZERO`, which replaces destination alpha even on zero-alpha fragments. No clear was captured on the bound plane during the trace (`psn-plane-draw-7672.log`). PID `18464`, HWND `2293778`, repeated the probe with only `Video.Resolution` changed to `1920x1080`. The plane still bound at `1280×1080`, pitch `0x1400`, and the same rectangles were visible (`psn-plane-1080-network.png`, `psn-plane-1080-18464.log`). Both processes shut down normally. The resolution setting alone does not reproduce RePSN's `1920×1080` target or remove the cutouts.
- Plane coverage probe: Release x64 passed 150/150 tests. PID `2816`, HWND `525372`, opened the native **Network** column over Minecraft's **Load** tab with Backspace and navigated to **Friends**. The probe changed destination alpha blending from `ZERO` to `ONE_MINUS_SRC_ALPHA` on the bound VSH plane for alpha `ADD` with source `ONE`. At `(450,322)` and `(610,320)`, the unchanged **Load** frame measured `157/157`; with XMB open, the baseline measured `157/54`, and the probe measured `31/31`. The rectangles around text and icons disappeared from the **Network** capture, with stronger overall background dimming (`psn-plane-coverage-network.png`). At `1500×800`, the viewport measured `1422×800` with 39 pixels per side. **Back to Game Screen** restored keyboard input in the same window; Cross opened Tutorial settings. Tutorial then stalled at `Finalizing…` with **Online Game** unchecked. RPCS3 shut down normally (`psn-plane-coverage-2816.log`). This verifies the visual effect and input handoff at **Load**; firmware blend semantics and behavior over a loaded world remain unverified.
- Offline HLE control with NP and NetCtl tracing: PID `18324`, HWND `1573616`, reached the Tutorial world with **Online Game** unchecked. Triangle opened inventory and Circle closed it; Backspace did not display the native in-game XMB. `NetStartDialogLoadAsync` and `UnloadAsync` both ran. The trace shows `(4J) Post processing` starting, with no `sceNpMatching2Init2`/`sceNpManagerGetNpId` calls on `thread_autoload` before the world loaded. Offline LLE sysutil PID `2816` called those two functions before `(4J) Server` returned its VM allocation and exited, with no Matching2 context creation. The local Minecraft source has an offline path that skips `GetServerContext()`, and its matching path returns early on an NP ID lookup error; this is consistent with the traces but does not establish the exact retail branch. Closing PID `18324` exceeded the 16-second wait and logged `CELL_ENOTCONN` during game exit; the host process exited afterward (`psn-world-hle-np-18324.log`).
- Offline LLE result trace: Release x64 passed 150/150 tests. PID `3404`, HWND `1376452`, opened **Network** over **Load**, then **Back to Game Screen** returned keyboard input and Cross opened Tutorial settings. **Online Game** was unchecked. The `thread_autoload` call to `sceNpManagerGetNpId` explicitly returned `SCE_NP_ERROR_OFFLINE` (`0x8002aa0c`). About 191 ms later `(4J) Server` exited; the screen remained on `Finalizing…`. `NetStartDialogLoadAsync` ran, but `UnloadAsync` did not. RPCS3 shut down normally (`psn-np-result-3404.log`). The new trace confirms the NP return value without changing authentication or dialog behavior.
- Connected HLE control: PID `17544`, HWND `1049338`, used the same diagnostic build and the offline HLE config with only `Internet enabled` switched to `Connected`. Keyboard input reached Tutorial settings. `NetStartDialogUnloadAsync` wrote `0x0`, consistent with HLE NetCtl checking for an obtained IP address. With **Online Game** unchecked, `thread_autoload` still called `sceNpMatching2Init2` and `sceNpManagerGetNpId`; the latter returned `SCE_NP_ERROR_OFFLINE`. `(4J) Server` exited about 168 ms later, and the visible screen stayed on `Finalizing…` (`psn-np-result-online-finalizing.png`). RPCS3 shut down normally (`psn-np-result-online-17544.log`). The same failure with HLE sysutil and a successful NetStart unload rules out missing LLE callback delivery as a requirement for reproducing the stall.
- Firmware 4.93 sign-in trace: VSH `0x22f32c` calls the `0x5012` wrapper at `0x5fd714`. The wrapper validates the 24-byte input and passes its address and the output pointer in the syscall descriptor (`0x5fd7c0–0x5fd7d0`). On success, `0x22f350` feeds the 512-byte output to the encoder at `0x23a4b0`, whose alphabet pointer at `0x6c31c0` resolves to the Base64 alphabet. The next header uses the name at `0x6c30dc`, `X-I-5-Passphrase`. The failing call is on the request-header path, before ticket receipt. The stable syscall stub does not produce these bytes, so its successful sign-in does not establish the operation's output format.
- Connected HLE NetStart fix: [`dc8a1bec1`](https://github.com/kkerneldev/rpcs3/commit/dc8a1bec1) makes NP dialogs require both an obtained IP address and NP `ONLINE`; network-only dialogs retain the IP check. Release x64 passed 150/150 tests. Against the same connected HLE config as PID `17544`, PID `20040`, HWND `787454`, returned `0x80130190` from the NP dialog. Tutorial started `(4J) Post processing`, loaded into the world, and responded to Triangle and Circle (`psn-netstart-status-world.png`, `psn-netstart-status-inventory.png`). This verifies local play with Internet enabled and PSN offline. The host did not exit within the 16-second close wait; in-game XMB with a loaded world and Reborn sign-in remain open.
- Offline firmware NP control: PID `8160`, HWND `1181572`, loaded `libsysutil_np.sprx` and `libsysutil_np2.sprx` alongside firmware sysutil and HLE NetCtl. `NetStartDialogLoadAsync` ran, with no HLE `UnloadAsync` in the log. Matching2 created its firmware event port and queue on `thread_autoload`; about 157 ms later `(4J) Server` exited. The native XMB appeared over `Finalizing…`; **Back to Game Screen** exposed the same stalled screen (`psn-native-np-world.png`, `psn-native-np-return.png`, `psn-native-np-8160.log`). Loading the firmware NP libraries alone did not restore offline world loading.
- Adding firmware `libnetctl.sprx` to that control loaded all three firmware network libraries in PID `16672`, HWND `1312644`. The game window showed a black frame at capture time; Circle and Backspace did not restore visible UI. RPCS3 shut down normally (`psn-native-netctl-np-16672.log`). Firmware sysutil created the IPC event queue with key `0x8006010000000100`, and `SceVshSysutil` connected to it. In `libsysutil.sprx`, `cellSysutilCheckCallback` at `0x4e98` polls the queue via `0x19c78`; it dispatches `data1` as the dispatcher code and passes `data2` and `data3` as arguments. Dispatcher `0x100` reaches the four game callback slots via `0x51a4`.
- [Sony's PS3 guide](https://manuals.playstation.net/document/en/ps3/current/game/3start.html) documents **Game > Quit Game** from the in-game XMB. RePSN's VSH log at `0:16:18.474506` forwards `CELL_SYSUTIL_REQUEST_EXITGAME` to the guest child, unloads `xmb_ingame.sprx`, and later releases the game's memory container in the same VSH session. The Reborn trace `psn-hybrid-18624.log` shows the VSH sending dispatcher `0x100`, status `0x101`, to the connected game port at `0:05:24.223656`. The last recorded game poll of that queue was about 8.4 seconds earlier, when the RSX had switched to the VSH FIFO. The game did not exit; VSH logged `shutdown sequence timed out. : code=863` and called `sys_sm_shutdown(0x200)` roughly 15 seconds after sending the exit request. This identifies the restart as the firmware timeout path.
- PID `13632`, HWND `4263758` (`psn-quit-rsx-13632.log`): the firmware sysutil queue accepted NetStart events `0x801`, `0x802`, and `0x803`; Minecraft called `cellNetCtlNetStartDialogUnloadAsync` twice. RPCS3 commit `9f29db40b` contains the callback routing. A separate Quit Game probe switched to the game RSX FIFO after the native exit request at `0:03:02.940717`. Minecraft called `_sys_process_exit(0)` about 240 ms later from its main menu. The final game frame stayed visible and VSH still timed out at `0:03:17.855246`; return to an interactive XMB and exit from a loaded world remain unverified. Release x64: 150/150 tests.
- PID `7872`, HWND `525934` (`psn-quit-cleanup-7872.log`): with the network connected, PSN signed out, and firmware `libsysutil.sprx` selected, Minecraft loaded the existing Tutorial after **Continue playing offline**. Backspace opened native **Game** and **Friends** over the world; **Back to Game Screen** returned keyboard input, confirmed by opening and closing the inventory. At `1500×800`, the image occupied `1422×800`; icon and label rectangles were absent, and the world was darkened under XMB. **Game > Quit Game** reached `_sys_process_exit(0)` in 1.86 seconds from the loaded world; VSH still hit code `863` and stopped the emulator. VSH used local profile `00000003` (User 1) despite `--user-id 00000002`; this run does not establish Kosmos sign-in.
- PID `19632`, HWND `590598` (`psn-game-psn-kosmos-19632.log`): manually selecting Kosmos switched VSH to `home/00000002`. Both automatic sign-in and explicit **Sign In** failed in VSH `SceNpAacWorker` at `sys_ss_sec_hw_framework(0x5012)` with `0x8001051D`. The explicit attempt displayed `8001051D` on screen. The correct profile reproduces the authentication failure before ticket receipt.
- PID `16416`, HWND `1442862` (`psn-quit-teardown-trace-16416.log`): **Quit Game > Yes** from the Minecraft main menu reached `_sys_process_exit(0)`. All seven SPU host threads joined. Teardown then stalled inside `sys_spu_thread_group_terminate` for group `0x4000900` until VSH logged code `863`.
- PID `16768`, HWND `5965140` (`psn-quit-spu-exit-16768.log`): with local SPU cleanup, **Quit Game > Yes** removed three SPU groups and reached `sys_rsx_context_free(0x55555552)`. The original VSH main thread attempted to destroy container `0x3f000004`; it still had `0x100000` bytes charged, so destruction returned `CELL_EBUSY` and recreation returned `CELL_ENOMEM`. The resulting black screen kept the same host window but did not return usable XMB. The Minecraft log shows a `sys_vm_memory_map` with `psize=0x100000` and no corresponding guest `sys_vm_unmap` before exit.
- PID `2896`, HWND `2294850`: a local 4.93 VSH patch used the same request-send path for Reborn NAV without constructing the legacy TRM header. Kosmos signed in; nginx recorded `POST /nav/auth` HTTP 200 (490 bytes) and `get_self_profile` HTTP 200. The test log showed neither `sys_ss_sec_hw_framework(0x5012)` nor `8001051D`. This confirms firmware sign-in on the experimental runtime; it does not demonstrate Minecraft's own online session.
- The same PID then launched Minecraft from **Game** and confirmed **Quit Game** at its main menu (`psn-quit-vm-exit-2896.log`). The game exited, the renderer selected VSH FIFO `0x55555551`, and the original VSH unloaded `xmb_ingame.sprx`. The game frame remained on screen. This trace did not reproduce container recreation with `CELL_ENOMEM`; two child condition-handle destroys returned `CELL_EBUSY`, followed by `CELL_EPERM` when VSH destroyed shared mutex `0x8006010000000020`. Same-window return and relaunch remain unverified.
- A later run with child condition cleanup (`psn-quit-cond-exit-13344.log`) returned from the Minecraft main menu to **Game** in the same host PID `13344` and HWND `2360386`. VSH unloaded `xmb_ingame.sprx`, recreated the game container, and allocated a new RSX context `0x55555553`. Keyboard input selected Minecraft again, but relaunch hit `CELL_EEXIST` for sysutil shared memory key `0x8006010000000010` and froze on an unmapped write at `0x1c` in `libsysmodule`. The trace records both errors; it does not establish that one causes the other. Return from a loaded world and a successful second launch remain unverified.
- With the NAV patch labeled `1.21`, Kosmos signed into XMB and loaded the saved Minecraft Tutorial offline (PID `16652`, HWND `5309554`). The game still showed its own PSN sign-in prompt. Short PS opened the translucent native overlay over the loaded world at `1500×800`. Reopening the overlay hit a fatal RSX FIFO error at `GET=0x615c` in the VSH context `0x55555551` (`psn-world-fifo-reopen-16652.log`), so this run did not verify Quit Game from the world.
- With child mmapper cleanup, **Quit Game → Yes** from the loaded offline Tutorial returned to the original VSH in PID `7720`, HWND `8193826`. Guest process `0x110c400` exited with status `0`, teardown freed memory handle `0x810dc00`, and VSH rendered its menu in RSX context `0x55555553` and accepted keyboard input. The next launch attempt allocated sysutil shared memory key `0x8006010000000010` successfully. The trace then recorded a SELF metadata decryption failure (`CELL_ENOEXEC`) while starting `NPIA00025`, followed by the unmapped write at `0x1c` in VSH `libsysmodule`. The second Minecraft launch remains unverified (`psn-mmapper-retest-7720.log`).
- With per-context FIFO return state, PID `13980`, HWND `1115808` opened native XMB three times over the loaded offline Tutorial. **Back to Game Screen** restored keyboard input, verified by opening the Minecraft inventory. The reopened overlay rendered **Friends** and **Game**, and **Quit Game → Yes** returned to the original VSH. No fatal FIFO error occurred in this run. Reselecting Minecraft after its tile finished loading reproduced the SELF metadata error and VSH `libsysmodule` fault.
- Under Kosmos in PID `10536`, retrying failed SELF decryption with the normal key selection let the second Minecraft process load its imports and allocate shared memory. The second launch still showed a black screen. On the first exit, the child's mutex destroy returned `CELL_EPERM`; on the next launch VSH's mutex create returned `CELL_EEXIST`, and the new child repeatedly failed to open the corresponding condition (`0x8006010000000030`, `CELL_ESRCH`). Evidence: `psn-self-retry-10536.log`, `psn-self-retry-vsh-live.png`, `psn-self-retry-second-title.png`.
- With child mutex cleanup and the RSX allocation guard from [`144cd676d`](https://github.com/kkerneldev/rpcs3/commit/144cd676d), the local Release x64 probe passed 150/150 tests. Kosmos launched `NPUB31419` twice from **Game** in PID `2484`, HWND `525818`. Both runs reached the Minecraft main menu and exited with status `0` through **Quit Game → Yes**. The first child's explicit mutex destroy still reported `CELL_EPERM`; exit cleanup closed its remaining handle, and VSH destroyed its own condition and mutex. On the next launch VSH created the pair `0x8006010000000020` / `0x8006010000000030` and Minecraft opened it without the previous `CELL_ESRCH`. The second game rendered in RSX context `0x55555555`; after exit, original VSH selected `0x55555556`. Evidence: `psn-mutex-rsx-2484.log`, `psn-mutex-rsx-second-main.png`, `psn-avatar-wire-return-vsh.png`. **Connect to PSN** ran the HLE NetStart load and unload callbacks but did not sign Minecraft in.
- The hybrid probe kept `libsysutil.sprx:lle` and routed guest `cellSaveData*` calls to HLE. PID `18624` read 20,748,819 bytes from `GAMEDATA` but stopped at `Initializing server / Finalizing…`. Keyboard PS opened native XMB and a second PS returned to the same loading screen. PID `5452` reproduced the stall with a new Tutorial, and `(4J) Server` exited without creating `(4J) Post processing`, which the HLE control did create. The rectangular artifacts are visible in `psn-hybrid-new-tutorial-overlay.png`; the return is shown in `psn-hybrid-new-tutorial-return.png`. Both processes completed host shutdown. The `libnetctl.sprx:lle` control loaded that module but did not reach world selection. `NetStartDialogUnloadAsync` appears in the working HLE control but not in the hybrid Tutorial traces; its role in the stall remains unverified.
- In the baseline retry (PID `5448`), Minecraft started its SPURS group, then the Vulkan window stayed black after a semaphore timeout at `0x40000030`. It did not reach world selection or close through the host window. For IPC key `0x8005911010000000`, the container allocation preceded the ordinary allocation with `0x8200` and both succeeded. The reverse ordering remains unverified.
- With `libsysutil.sprx`, `libnetctl.sprx`, and `libsysutil_np.sprx` in LLE, Kosmos loaded the offline Tutorial in PID `9320`, HWND `525870`. The full Friends card for Kernel displayed its red color and Spider-Man avatar over the live world; VSH wrote and read the corresponding `friendim` cache file. Kosmos's own card displayed `80022D86`. **Quit Game → Yes** switched the renderer to the game context, then VSH booted again in the same host process and selected context `0x55555550`. Firmware exported `sceNpInit`, but Minecraft called HLE `sceNp2Init`, which calls HLE `sceNpInit`; the loader had ignored `libsysutil_np2.sprx`. Evidence: `psn-game-np-lle-9320-evidence.log`, `psn-game-np-lle-kernel-card-ready.png`, `psn-game-np-lle-self-card.png`.

- Adding `libsysutil_np2.sprx:lle` in PID `15684` loaded firmware `sceNp2Init` and started `SceNpMatching2Send`, which queried `static-resource.np.community.playstation.net`. Minecraft rendered its title menu, but Cross and Down did not advance it. The still-HLE `sceNpCommerce2Init` and `sceNpCommerce2CreateCtx` returned initialization errors. The trace has not established whether those errors caused the menu behavior. Reborn's nginx log had only the preceding VSH `/nav/auth` request; there was no evidence of a separate game ticket. Evidence: `psn-game-np2-15684-evidence.log`, `psn-game-np2-after-start.png`.
- Turning on LLE for `libsysutil_np_commerce2.sprx` as well did not reach profile selection on two launches (PIDs `17292` and `37904`). The window stayed on `Building SPU Cache…` even after the log selected VSH FIFO `0x55555550`. Neither run reached Minecraft; this does not establish where its Commerce2 initialization fails. The probe was returned to the prior three-library configuration. Evidence: `psn-game-commerce-vsh-17292.log`, `psn-game-commerce-vsh-37904.log`.

### 2026-12-13: Text Chat deployment and Block List

- Deployed server `6d8f845` at `/opt/psnreborn/psnserver`. `/healthz` returned `operational`. Binary SHA-256: `b019f502be5e9d8ab9d29b54dac9d3c1e466684f20a25a6eeabade9b52f52c20`.
- On RPCS3 `be759c06`, Kosmos signed in, bound XMPP, fetched stored messages, and selected **Start New Chat → Text Chat**. VSH called `sys_net_bnet_select` three times with `nfds=0` and received `EINVAL`. After those calls, it opened Matching2 sockets and read data on both. The UI displayed `80022B0A` (`psn-friends-trace-result.png`); the deployed server logged no room-create IQ for this run. The zero-descriptor calls have not been shown to cause the dialog.
- Following [Sony's Block List steps](https://manuals.playstation.net/document/en/ps3/current/friends/addblocklist.html), Kosmos removed Kernel from Friends, then used **Add to Block List** on Kernel's received test message. PostgreSQL recorded the block at `14:14:43 UTC` and zero friendship rows for the pair. **Block List** still displayed `No persons have been added.` after reopening (`psn-friends-blocklist-reopen.png`). Live list display, unblock, and message rejection need confirmation.
- After sign-out and sign-in, **Block List** displayed Kernel (`psn-friends-blocklist-after-reconnect.png`). The first option in that menu is **Compare Trophies**; selecting it returned `8002292D`. The server returned HTTP 404 for the blocked target's trophy data. The test block was then removed and both friendships restored in one PostgreSQL transaction. **Delete from Block List** was exercised afterward against the cached entry, so it does not establish that XMB removed a server-side block. Live message rejection remains unverified.
- Repeated the block and unblock with privacy IQ tracing on `fa6791c`. The live client used `jabber:iq:privacy`: list `set` at `14:29:07 UTC` added the row, and the two `get` requests after sign-in reloaded it. **Delete from Block List** sent a list `set` at `14:30:00 UTC`, but XMB remained on `Deleting… Please wait.` and the row remained. Removed the second test row and restored both friendships in one transaction. The **Sent** folder also opened and showed existing sent-message entries.
- On `23f0e19`, Kosmos selected **Delete from Block List** for Kernel in XMB. The server applied the privacy IQ at `14:39:29 UTC`; the active test block count dropped from one to zero. XMB still displayed `Deleting… Please wait.` (`psn-unblock-fix-after-wait.png`). Both test friendship rows were restored separately after verification.
- On `a797d64`, the server sent an XEP-0016 privacy list push after acknowledging each edit. XMB immediately reread the list after the block at `14:44:34 UTC` and after the removal at `14:45:03 UTC` on the same session. **Block List** showed Kernel without signing back in (`psn-push-blocklist-immediate.png`), then showed `No persons have been added.` after **Delete from Block List** (`psn-push-unblock-result.png`). PostgreSQL confirmed zero matching block rows after removal.
- The native XMPP integration test on `c03cbe7` passed on PostgreSQL 14: a normal message to a blocked account returned `not-acceptable`. No live XMB message attempt was made while the block was active. The two test friendship rows were restored after removing the block.
- A fresh XMB launch on `be759c06` with `xmb-network-probe.yml` reproduced Text Chat error `80022B0A` (`psn-chat-recheck-result.png`). RPCS3 logged the Matching2 agent lookup and two nonblocking connection attempts; the VPS saw no `roomcreate` or `joinroom`. This run did not reveal which discovery document supplied the agent.
