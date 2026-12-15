# PS3 XMB wire compatibility

The gateway targets PS3 XMB clients configured to connect to PSN Reborn. Its account and social data must come from the existing PSN Reborn backend. It does not authenticate Sony accounts or forward credentials to Sony.

Before publishing an XMB build or rotating the gateway certificate, check the **public HTTPS origin** against the CA directory from a locally installed 4.93 firmware:

```powershell
.\psnctl.exe check-xmb-tls https://psn.lcereborn.xyz 'C:\path\to\RPCS3\dev_flash\data\cert'
```

The command exits nonzero on failure and uses only the supplied firmware roots, including the PEM bundle in `CA_LIST.cer`. If a reverse proxy terminates TLS, configure the full certificate chain on that proxy. A passing preflight checks hostname and chain over TLS 1.2; the XMB registration, sign-in, and profile checks in [RPCS3 acceptance](RPCS3-ACCEPTANCE.md) are still required. Do not include firmware or its CA directory in packages.

| PS3 flow | Public evidence | PSN Reborn status |
| --- | --- | --- |
| Basic resource timer | [OpenPak account wire notes](https://github.com/openpak/np-account/blob/e654479d4613c113ca7cf36a79fc3f6f6582c28c/docs/protocol.md) | `GET`/`HEAD /np/resource/basic/ttl.xml` serves optionally signed XML. Console acceptance unverified. |
| XMB telemetry | Same wire notes | `GET`/`HEAD /nsx/log` and `/nsx/sec/R9MD3C3K` acknowledge with an empty response. |
| Firmware resources | Same wire notes | Network probes, empty NSXVID/NSXWSV feeds, update list, and ticket-authenticated media-info acknowledgement are implemented. No NSX signature format is established by these sources. |
| Native account discovery | [Country TLV wire layout](https://github.com/openpak/np-account/blob/e654479d4613c113ca7cf36a79fc3f6f6582c28c/internal/native/countries.go) | `POST /native/{service}/getCountries.action` advertises US and UK English locales. HTTP tests check binary framing. |
| Console clock sync | [OpenPak clock ticket implementation](https://github.com/openpak/np-account/blob/e654479d4613c113ca7cf36a79fc3f6f6582c28c/internal/nav/clock.go) | `POST /nav/auth` accepts only `serviceid=SCEI-0`, returns unsigned v4.0 ticket with UTC time. It carries no account identity and cannot authenticate a user. |
| Account binding and sign-in | [Native account and ticket provenance](https://github.com/openpak/np-account/blob/e654479d4613c113ca7cf36a79fc3f6f6582c28c/docs/provenance.md) | Optional `PSN_NATIVE_TICKET_KEY` enables PostgreSQL-backed `/native/reg/bindAccount.action` and signed `/nav/auth` tickets over server-side TLS (`PSN_TLS_CERT` and `PSN_TLS_KEY`). Requires an operator Ed25519 PKCS8 key. The signature is specific to PSN Reborn. Console acceptance remains unverified. |
| Self profile | [OpenPak community wire notes](https://github.com/openpak/np-community/blob/85c6bed351d9498d5fbb496cc908b90389b201e0/docs/protocol.md) | `POST /basic_view/sec/get_self_profile` returns the current PostgreSQL profile after checking the ticket, account status and account epoch. RPCS3 with the 4.93 Reborn patch received HTTP 200 over HTTPS and displayed the full profile card. |
| Public profiles and background updates | [OpenPak community wire notes](https://github.com/openpak/np-community/blob/85c6bed351d9498d5fbb496cc908b90389b201e0/docs/protocol.md) | Public lookup returns active public profiles only. Ticket-authenticated playtime, console-info and media-info acknowledgements do not store telemetry. |
| XMPP and friends | [OpenPak community](https://github.com/openpak/np-community/blob/85c6bed351d9498d5fbb496cc908b90389b201e0/docs/protocol.md) | Optional `PSN_NATIVE_XMPP_ADDR` serves direct TLS, ticket SASL, bind/session, roster reads and updates, friend subscription changes, presence, and text messages. Both privacy IQ namespaces share the PostgreSQL Block List with the HTTP API. Stored fetch and subsequent polls replay eligible messages. XMB tests with two accounts are pending. |
| Trophies | [OpenPak trophy XML](https://github.com/openpak/np-trophy/blob/044d71b2fb53bac1489dfd2077129aa8c6ea2944/native/trophy.go) | Native XML sync uses the PostgreSQL catalog, preserves first-unlock dates, and rolls back on unknown definitions or grade mismatches. Reads apply profile visibility and blocks. The summary returns counts; the other three read routes return empty lists, matching the available public implementation. |
| Update and service discovery | [OpenPak account/community wire notes](https://github.com/openpak/np-account/blob/e654479d4613c113ca7cf36a79fc3f6f6582c28c/docs/protocol.md) | The trophy resource advertises a signed `alive` document when `PSN_TROPHY_SERVICE_HOST` names the public HTTPS gateway and `PSN_TROPHY_RESOURCE_KEY` is set. Without a host it advertises maintenance. The PS3 update list includes no firmware image. Matching2 discovery can advertise an explicitly configured agent for Minecraft `NPWR05636_00`, using the captured `agent-fqdn` element with `id`, `status` and `port` attributes. |

RPCN's custom transport is separate from native XMB traffic. A passing HTTP replay does not prove that the client can reach the gateway, trust its TLS endpoint, or complete sign-in. Verify those separately with an authorized PS3 or XMB environment before publishing any compatibility claim.

RPCS3 acceptance uses the [Pier procedure](RPCS3-ACCEPTANCE.md). Upstream RPCS3
does not provide this native XMB path.

## What's New, account management and trophies on firmware 4.93

- **What's New:** RegCam creates a guest store session with operation `0x42`
  (`0xD0F30`). The form encoder at `0xE3E48` writes country, language and
  date fields; the parser at `0xDC128`/`0xDD9AC` reads the `0x5E` record
  and its `0x5D` element. On December 12, XMB rejected the initial
  four-byte error reply. With matching locale field prefixes supported,
  the `23:17:23 UTC` request got 108 bytes and XMB immediately called
  `/native/store/delSess.action`. Reborn acknowledges that logout over
  HTTPS. Guest tokens cannot authenticate any account route. A live trace on
  RPCS3 `21464756` reached `0xD5720` with result `0`, `0xD5734` with result
  `4` (the nested element offset), and `0x67688` with request status `0`.
  The registry writes for country, language and date at `0x67434`, `0x6746C`
  and `0x674B0` each returned `0`. A run without the debugger confirmed
  the selected US/English locale and test birth date in the active profile's
  `npguest` registry values. The subsequent `/nsx/log` still reported
  `bg/18`, and the form reopened at `23:52:44 UTC` without another feed GET.
  RegCam contains a separate `bg` fallback at `0x502C`; the registry write and
  telemetry do not establish whether that fallback supplied this request.
  A clean `21464756` boot with Explore patch 1.0 queried Sony's
  `nsx.sec.np.dl.playstation.net`, `nsx.np.dl.playstation.net` and
  `nsx-e.np.dl.playstation.net` after local-profile sign-in. The loader still
  counted one applied patch on the second Explore load. At `00:04:29 UTC`
  the same run fetched the Reborn US XML (`200`, 877 bytes), then at
  `00:04:42 UTC` fetched both JPEGs (`200`, 18449 and 19859 bytes) with
  `product=0085&country=us`. `SceWBoardQuery` read the XML and Explore wrote
  and read both JPEGs through `CachePool/icon/Content`.
  RegCam `0x67470–0x674AC` saves the birth date as `year << 16 | month << 8 | day`.
  Explore `0x20A698` reads registry keys `0x82–0x84`. Its check at `0x20A3D0`
  requires country and language but tests the high bit of the absolute date,
  rejecting ordinary packed dates. At `0x20A3F0–0x20A3FC`, patch 1.1 checks
  that the packed date is nonzero, retaining both locale checks. After a clean
  boot, Kernel's saved locale opened the tile view without the guest form.
  XMB fetched XML at `00:14:33 UTC`, the JPEGs at `00:14:45–46 UTC`, and the
  Minecraft information page at `00:15:11 UTC` (HTTPS 200, 166 bytes).
  Screenshots: `psn-whatsnew-patched-open.png` and `psn-whatsnew-minecraft-page.png`.
  A later cold boot reproduced the form despite patch 1.1 being present
  in memory: the Explore predicate had country and language but a zero
  date, and returned `0`. The sign-in trace at VSH `0x1BC034` saw key
  `0x84` written with zero and `0x1BC038` returned success. VSH patch
  1.19 skips this write when the sign-in date is zero and retains the
  original write for a nonzero date. Resubmitting the form at `07:12:12 UTC`
  returned HTTP 200 (108 bytes), then the logout returned 200 (4 bytes).
  A clean restart without GDB on RPCS3 `21464756` loaded patch 1.19;
  Kernel's date stayed nonzero after sign-in and What's New opened without
  the form (`psn-whatsnew-119-restart.jpg`).
  Kosmos exposed another case: the registry stored a date, but the live
  predicate saw `us`, `en`, and a zero date. The stock fast path at
  `0x20A6CC` consulted a cache-valid byte that can be set by locale alone.
  Explore patch 1.2 consults the cached packed date at `-0xF98(r9)` instead;
  a zero date retries the registry read. After restart, Kosmos opened both
  tiles and the Minecraft HTTPS page (`psn-whatsnew-12-kosmos.png`,
  `psn-whatsnew-12-minecraft-page.png`).
  Feed revision 3 shows Minecraft and Grand Theft Auto V using JPEGs
  prepared from their supplied `ICON0.PNG` artwork (`BLES01976` and
  `NPUB31154`). Both tiles link to HTTPS game information pages. Explore
  fetched `gta-v.jpg` but skipped `minecraft.jpg?v=3`; the feed now uses
  a new plain filename, `minecraft-icon.jpg`, to refresh the image cache.
  After restarting RPCS3 `72bd32f1a`, Kosmos saw both supplied images in
  What's New (`psn-game-tiles-both.png`). Both served JPEGs matched the
  SHA-256 hashes of the embedded files.
  Revision 4 serves PNGs with transparent padding. GTA V keeps the alpha
  channel from its original icon; Minecraft's original artwork is opaque.
  After restart, Explore rendered both PNGs with transparent padding and
  its own `NEW` badges (`psn-game-png-live.png`). Both links use the browser
  action documented in Sony's What's New guide.
- **Account Information:** XMB opened the Account Management menu after
  `authenticate.action` returned HTTP 200 with 222 bytes. The password
  operation is `0x71` (`0xD1100`); `0xE2674` selects descriptor index 4
  (`password=`). This identifies the request field. It does not establish
  that the Account Information screen accepted the password reply. A repeat
  on `21464756` left the selection on Account Information without opening a
  child screen. `explore_category_psn.elf:0x10AF8–0x10B04` maps
  `seg_cam_change_info` to `0x18`. The table at `0xE04A0` maps that action
  to custom-render mode `0x3A`; `0x12234` loads the mode and `0x12304`
  passes it to the `custom_render_plugin` dispatch at `0xA21C`. The same
  path looks up `regcam_plugin` at `0x1248C`. These are local dispatch
  points to check before changing the CAM server reply. RegCam uses
  `ctx->data + 0x167C` as a string object: `+0x14` is checked for a
  nonempty value and `+0x18` chooses inline or heap storage. The former
  is the `+0x1690` password-verification gate at `0x672B0`.
  The running `explore_plugin` also contains this action mapping at
  `0x186D10–0x186D1C` and dispatch at `0x188498`. It has a separate
  XML-view selector: `0x185C98` checks action `0x18`; if the word at
  `0x2CB360` is not `1` and the word at `0x2CB35C` is `0`, the branch at
  `0x185D60` exits without choosing any Account Information view. A
  RegCam interface callback at `0x1825E8` receives `0x2CB35C` as its
  output pointer. A live probe resolved that callback to RegCam `0x477C`:
  it returned `0`, and both selector words stayed zero. RegCam
  `0x4854–0x4864` copies context words `+0x134/+0x138` into the output.
  The CAM response handler `0x6B31C–0x6B330` populates these from the
  decoded `0x5F` and `0x5E` records respectively. The `0x5F` decoder
  (`0xD9048–0xD9098`) maps payload word `+0x0C`
  value `1` to age group `3`; the `0x5E` decoder at `0xDDA98–0xDDAB0`
  copies payload word `+0x22` to the master-account selector. The server
  sets both words to `1` for its adult master-account CAM session.
  With no Store capability flag, Explore selects
  `category_psn.xml#seg_cam_change_info_no_psstore` (or its multilingual
  variant). The deployed response opened the live submenu on `21464756`.
  Sign-In ID, Password, Name and Address open RegCam's `QrCodeCam` screen;
  `verifyAccountPass.action` was not sent in that run. Function `0x39F98`
  constructs that screen via `0x916CC`; RegCam state `0x43` selects it
  at `0x13164–0x13188`.
  A live breakpoint trace of Account Information → Name on RPCS3
  `72bd32f1a` with firmware 4.93 confirmed RegCam base `0x01910000`.
  At `0x01923768` (module `0x13768`), the call to `0x12C84` already
  receives `r5=0x43`. The next stop at `0x01949F98` (module `0x39F98`)
  has LR `0x0192318C` (module `0x1318C`) and `r7=0x43`, confirming
  that the main scene dispatcher constructs `QrCodeCam`. The state is
  already set before scene construction; changing the Name response
  cannot change this dispatch. A second live trace hit module `0x15AAC`
  with `r5=0x43` before `0x13768`. Static disassembly shows that
  `0x15734–0x15748` indexes the startup table at `0x105E8C` by mode
  (`ctx+0x0C`, 20 bytes per entry), and `0x15A60–0x15AA4` passes the
  selected initial scene to the dispatcher. A third live trace at
  `0x15734` read `ctx+0x0C = 9`. At `0x15A60`, `r30` pointed to the
  selected row; its five words were `01A097A0 01A097A8 00000043
  00000000 00000000`. This matches mode `9` in the file (`0x105F40` in
  the first segment), with relocated strings `Reg0` and `Welcome`.
  The alternate mode-9 row selected through `0x5DC0` contains
  `close_list` and `focus_category psn`; it is not the Name form.
  The legacy response path remains in `0x6D900–0x6DA1C`: operation
  state `7` calls `0xCEA94`, which parses Name through `0xD8C18`.
  The built-in CAM callback at `0x5CF44` handles event `0x101`;
  its mode dispatch (`0x5D018`) selects `0x5D0C8` for mode `9`, then
  `0x5D440` dispatches scene `0x6A`. The scene constructor at
  `0x5CE78–0x5CEB0` uses resource flag `0x80`. For runtime patches,
  the row belongs to PRX segment 1 (ELF VA base `0x103100`), so its
  row at `0x105F40` has its scene at `+8` and flags at `+16`.
  RPCS3 patch offsets are `0x2E48` and `0x2E50` respectively.
  VSH `0x222F14` and `0x222FCC` build the separate HTTPS Profile and Avatar
  update paths. Patch 1.20 moves those builders to the existing Reborn
  HTTPS path with the original request encoder. Live Profile and Avatar
  confirmations both used `/basic_update/sec/update_self_profile`.
  VSH `0x215854–0x215BFC` builds its `profile` XML, including the signed
  ticket and optional profile fields; `0x2202F8` writes the language IDs.
  Avatar confirmation sends `<avatar size="l" id="2117"/>` for Miles Morales.
  The catalog downloads its image from the Sony CDN at
  `/avatar_m/WWS_A/A2117_m.png`. Migration `015` stores the verified stock
  selection with the rest of the profile. Self and public profile responses
  use the CDN HTTPS URL for the saved selection.
  The `WWS_A` audit found 79 HTTPS PNGs in IDs `1–200` and `1900–2350`.
  The additional verified IDs are `2027–2029`, `2031`, `2071–2082`, and
  `2103–2105`; the PostgreSQL profile test saves `2071`, checks that both
  self and public profiles return its URL. `2030` is absent from WWS_A but
  belongs to WWS_J.
  In a live 4.93 XMB session under Kosmos, the picker also saved the new
  stock ID `2073`. PostgreSQL reported `2073`, and reopening Avatar showed
  the matching image as the current avatar. Other selections in that
  session still returned HTTP 400 and showed `8002A10D`; their submitted
  IDs were not captured.
  After an emulator restart, the Friends list showed Kosmos's `2073` image.
  Opening the self card returned `80022D86`. Kernel's full card opened but
  showed the default image; the public profile returned an HTTPS URL for
  the current ID `2114`, and VSH passed that URL to `sys_fs_open`, which
  returned `CELL_ENOENT`. Both Sony CDN URLs returned HTTP 200 PNGs from
  Windows. Friends list rendering and full-card rendering are distinct checks.
  The profile parser at `0x226310` limits the URL to 127 bytes, then
  `0x226340–0x22634C` reads the decimal `id` attribute of `avatarurl`.
  For `2114`, the 79-byte URL fits the firmware buffer and the Friends
  cache matches the CDN PNG by SHA-256. Profile responses include the
  saved stock ID alongside the URL as of `4644ede`. After deployment,
  Kosmos still saw the default icon on Kernel's full card in the in-game
  XMB, while the Friends tile showed the Spider-Man avatar
  (`psn-avatar-wire-friends.png`, `psn-avatar-wire-kernel-card-ready.png`).
  The reverse check in standalone VSH also failed: Kernel opened Kosmos's
  full card (`psn-avatar-wire-kosmos-card-ready.png`), and the public profile
  request returned HTTP 200. At `0:11:06.943802`, VSH passed the HTTPS URL for
  `A2073_m.png` to syscall 801 (`sys_fs_open`, wrapper at `0xADB50`), which
  returned `CELL_ENOENT`. Kernel's Friends avatar cache already held the PNG.
  These observations confirm the failure after a successful profile lookup;
  the filesystem trace alone does not establish why the card's image loader
  took that path.
  In 4.93 `profile_plugin.sprx`, `0x3E350–0x3E3AC` compares seven bytes
  against `http://`. Its caller at `0x3E7BC` sends matching thumbnails to the
  downloader, which parses the original URI at `0x3DBC8` and `0x3DC14`;
  other strings go directly to the local image loader. Changing the compare
  length at `0x3E364` to four routes HTTPS URLs to the native URI parser
  without changing the URL or TLS settings. After restarting into VSH as
  Kernel (PID `8124`), the card downloaded to `/dev_hdd0/tmp/friendim/*.dat`
  and rendered Kosmos's `2073` (`psn-avatar-https-kosmos-card.png`).
  Kernel's self card still returned `80022D86`
  (`psn-avatar-https-self-card.png`). Kosmos reproduced it over the loaded
  Minecraft Tutorial (`psn-game-np-lle-self-card.png`). At 21:24:46–47 UTC,
  nginx recorded HTTP 200 for trophy discovery and `get_multi_user_info_privacy`,
  without `get_latest_trophies_privacy`; opening Kernel's card immediately
  before that did reach `get_latest_trophies_privacy` and rendered the avatar.
  In `profile_plugin.sprx`, `0x1F418–0x1F428` maps `0x80022D1A` to
  `0x80022D86`, `0x25C68–0x25CA4` maps `0x80030C18` to `0x80022D1A`,
  and `0x3F9F8–0x3FA30` maps `0x80010514` and `0x8001051C` to
  `0x80030C18`. These are static mappings; the live origin is unconfirmed.
  Regional CDN series use distinct paths: the audit found `WWS_J/J0001–J0050`,
  `WWS_E/E0001–E0040`, `SCEI/I0001–I0083`, and `3RD/30000–30009`.
  The live picker response matched `1` to `J0001`, `101` to `A0001`,
  `201` to `E0001`, `301` to `I0001`, and `1000` to `30000`. Reborn
  accepts these stock families using the picker IDs. Migration `021`
  moves old WWS_A selections `1–40` to `101–140` to preserve their images.
  The mixed 2000 series uses all three WWS directories: the picker sent
  `2087` for `J2087`, previously rejected with HTTP 400 and `8002A10D`.
  After the fix, XMB displayed `Update completed.`, reopened Avatar with
  the correct image, and the public profile returned its HTTPS URL.
  VSH `0x2127F4`,
  `0x21281C`, and `0x212988` look up `avatars`, `list`, and `avatarurl`;
  `0x212888` reads an `id` through the decimal conversion at `0x1BE7B8`.
  VSH `0x215404` writes the outgoing numeric avatar `id`; `0x215448`
  conditionally adds the `pap` attribute. The update response parser at
  `0x215EB8` also looks for `avatarticket`.
  VSH request dispatch selects `/basic_view/func/get_avatar_category` for
  operation `0x2E` (`0x222C50`) and `get_avatar_category_list` for `0x3E`
  (`0x222C64`). The separate builders reference `get_avatar_list` at
  `0x222DD4`, `get_available_avatar_list` at `0x222E8C`, and
  `update_self_avatar` at `0x222FFC`. These are distinct from the NSX
  `avatar.xml` resource; the references alone do not show which picker
  paths call them or how ownership is encoded.
  RegCam `0x74A3C` stores the `premium-avatar` type, and `0x646F0` calls
  the local `.edat` scanner at `0x61BF8`. The test profiles had no avatar
  EDAT fixtures, so premium selection and submission are unverified.
  The [Sony Account Management guide](https://manuals.playstation.net/document/en/ps3/current/accountinfo/accountinfo.html)
  lists Address as an editable Account Information item. In RegCam 4.93,
  the worker at `0x6F8C8` calls `0xCC22C` to decode residential address
  fields. The decoder at `0xDB818` searches for TLVs `0x4F`, `0x50`, `0x51`,
  `0x52`, `0x36`, `0x54`, then the worker copies those strings at
  `0x6FA40–0x6FB98`. The form serializer at `0xE2F74` uses the `address.`
  prefix with street lines `1`–`3`, `city`, `province`, and `postalCode`.
  Reborn stores CAM address updates in private, account-scoped columns
  (migration `017`) and uses the existing US province catalog for CAM.
  PostgreSQL integration verifies write and readback in a new CAM session;
  live XMB has reached the password prompt, with form readback still pending.
  RegCam notification operations use `getOptIn.action` (`0x2E`) and
  `setOptIn.action` (`0x2F`), with `scexOptinFlag` and `affiliatesOptinFlag`
  in the setter. `0xDF6EC` serializes the two optional flags as `true` or
  `false`. In the live Account Information flow, RegCam state `9` at
  `0x6D8B8` calls `0xD8B18`, which requires element `0x68`. Its payload is
  two big-endian 32-bit words in setter order: `1` means opt-out, `2`
  means opt-in. Sending `0x69` selects no matching element and results in
  `80023087` in this flow.
  Both routes require a valid CAM session and an active account with the
  matching epoch. Migration `014` stores the flags independently, defaulting
  existing accounts to opt-out.
- **Trophy Collection:** XMB's **Sync with Server** showed `80022D1A`
  before a sync POST. `np_trophy_plugin.elf:0x1D588` maps internal
  `80030C18` to that UI error. RPCS3 logged the trophy plug-in opening and
  recreating a zero-byte `_TROPSYS_/TROPSYS.DAT`, with unimplemented
  `sys_ss_protected_file_db` operations in that path. The live sync trace
  reached VSH `0x5FCFD0` with lookup status `0`, then trophy `0x2E608`
  from `0x2ED04` with `0x8001051C`, then `0x1D588` from `0x1D760` with
  `0x80030C18`. The call at `0x2ECE8` wraps local protected-file open
  (`0x3DB94` / `0x406A8`); this narrows the failure to protected-file
  handling before POST. In the static call path, `0x3FD8C` compares two
  20-byte results and writes a match flag. When the call succeeds but that
  flag is zero, `0x4063C` assigns status `0x1C`. A second live sync on
  `21464756` hit `0x3FE24` with status `0` after the stored-digest read,
  `0x40630` with a zero comparison flag, and `0x4063C` before both error
  mappings. The file log shows `TROPSYS.DAT` opened and closed at size zero,
  including after recreation, while syscall 861 reports `CELL_OK` for all
  observed operations. Server-side sync tests still do not prove a live
  trophy upload.

  Syscall 861 was traced again on `21464756`. Resolving the trophy PRX's
  VSH imports by NID separates lookup, read, and write:

  | Operation | Firmware caller and observed contract |
  | --- | --- |
  | `0x12` | NID `7CB16AA0`, VSH `0x5FCB28`. `r4` points to the session handle slot; `r5/r6` carry the `PARAM.PFD` path and its length. Live read/open used `r7=0, r8=3`; recreation used `r7=0x42, r8=3`. Later calls received handle `0` from the stub. |
  | `0x08` | NID `3065B3C3`, VSH `0x5FCF54`. `r4` is the handle, and `r5/r6` are `TROPSYS.DAT` and length `11`. Trophy `0x408C4` takes `r7`–`r10` from context offsets `+0x60`, `+0x74`, `+0x84`, `+0x58`. LV2 copies **in** the 20-byte key at `r7` (`0x21FED4`) and copies **out** two decrypted 16-byte blocks to `r8/r9` and the big-endian 64-bit logical file size to `r10` (`0x21FF40–0x21FF7C`). |
  | `0x0C` | NID `6B65C37C`, VSH `0x5FCDC4`. Reads the stored 20-byte digest into `r8` for the handle, file name and selector (`r4`, `r5/r6`, `r7`; selector `0` in the live run). Trophy `0x3FE1C` supplies the output buffer at `sp+0x78`; the loop starting at `0x3FE5C` compares it byte by byte with the digest computed at `0x3F1F8`. The latter uses the first lookup field as a 20-byte HMAC-SHA1 key (`0x41948`/`0x4CC14`, 64-byte pads `0x36`/`0x5C`) and reads the file in chunks of up to 512 bytes. |
  | `0x0B` | NID `38565603`, VSH `0x5FCE8C`. Write counterpart: trophy `0x3F3E8` computes the digest into `sp+0x78`, and `0x3F42C` passes that buffer as input through the same handle/name/selector shape. |
  | `0x04` | NID `CBF8BC6E`, VSH `0x5FCA80`. On the missing-entry create path, trophy `0x3FCA8` passes the handle and file name. Kernel `0x21F62C` takes the create branch on search result `8` and returns `0x80010507` if the record already exists. Successful creation writes the entry and refreshes the header (`0x21F6CC`, `0x21F730`). The plug-in then generates both 16-byte fields via syscall 865 (VSH `0x5FD990`) and sets the logical size to zero before calling `0x3F790`. |
  | `0x07` | NID `FE92A9D8`, VSH `0x5FD03C`. Trophy `0x3F7E8` passes the handle/name, the three buffers from the `0x08` layout and the logical size **by value** in `r10`. On success, `0x3F8C4` proceeds to compute and store the digest via `0x0B`. |
  | `0x02` | NID `535A7222`, VSH `0x5FCC00`. Only the handle is passed, after file/session cleanup. |

  The replay in `psn-trophy-protected-db.log` confirmed the `0x12 → 0x08 →
  0x0C → 0x02` sequence. RPCS3's file and syscall log additionally shows
  the recovery attempt: it deletes the empty DAT, opens `PARAM.PFD` with
  `r7=0x42`, then still takes `0x08` lookup success and `0x0C` read on the
  new empty DAT. No `0x0B` digest write occurs in either attempt.
  In the firmware, trophy `0x408FC` distinguishes lookup result `8` from
  success. With the create flag (`0x40`) set, result `8` reaches the
  initialization call `0x3FB68` via `0x4096C`. Lookup success runs
  `0x40458` instead; `0x40528–0x40550` determines whether to verify or
  initialize there.

  The local 4.93 `CORE_OS_PACKAGE.pkg` contains `lv2_kernel.self`. Its
  syscall table at `0x8000000000363BE0` resolves entry 861 through descriptor
  `0x8000000000337858` to `0x80000000002207AC`. Kernel addresses below omit
  the `0x8000000000000000` prefix. The dispatch table at `0x2208E0` maps
  `0x02/04/07/08/0B/0C/12` to handlers `0x220540/220308/21FFA4/21FDF4/
  21FCE0/21FBCC/22064C`. `0x220934` combines a nonzero internal status
  with `0x80010500`; the entry search returns `8` when it exhausts the
  chain (`0x21DE00`), yielding `0x80010508`. Opening a missing PFD itself
  without the create flag also returns `0x80010508`: `0x21C080` recognizes
  filesystem `CELL_ENOENT`, then `0x21C088` sets internal status `8`.
  The kernel writes and validates an eight-byte `PFDB` magic and an
  eight-byte version; it supports versions 3 and 4 (`0x21A77C–0x21A7BC`,
  `0x21BF14–0x21BF60`). The encrypted signature starts at `+0x20` of the
  96-byte header (`0x21A838–0x21A8A8`).
  Both metadata update (`0x07`,
  `0x21ED30`) and digest write (`0x0B`, `0x21F1EC`) refresh and write the
  PFD signature header through `0x21AD68`, before close. The close path
  (`0x2205A8`, `0x219DB8`) closes the backing file and releases the handle.

  [Apollo's PFD parser](https://github.com/bucanero/apollo-ps3/blob/7ea31e1ff1699ba53757d03dba6ca8379e57fa05/include/pfd_internal.h)
  describes big-endian `PFDB` v3/v4 entries. The entry table starts at
  `0x78 + 8 * capacity`; each record is `0x110` bytes, with the name at
  `+0x08`, a 64-byte encrypted area at `+0x50`, four 20-byte digests at
  `+0x90`, and the 64-bit size at `+0x108`. The kernel's `0x21E8FC` lookup
  also reads `0x110` bytes per record (`0x21DC88`); the name comparison
  starts at `+0x08` (`0x21DCBC`). `0x21EEB4–0x21EECC` indexes digests in
  20-byte steps in the unpacked record. The kernel accepts selectors 0–5
  (`0x21ED3C`, `0x21EF70`) and initializes all six in `0x21F680–0x21F6B4`.
  Apollo's public interface exposes only 0–3 and its structure labels the
  next 40 bytes as padding. The observed trophy path uses selector 0.
  During `0x07`,
  `0x21EC54–0x21EC80` stores both 16-byte blocks at the start of the entry's
  decrypted area before encryption at `0x21ED10`. During `0x08`, kernel
  `0x21EA40–0x21EAA0` decrypts the area and returns its first 32 bytes in
  the same order. The RPCS3 profile has no firmware-created `PARAM.PFD`
  for byte-level verification of serialization and signature generation.
  RPCS3 [`cbac00d03`](https://github.com/kkerneldev/rpcs3/commit/cbac00d03)
  binds syscall 861 and implements the observed open/close, entry creation,
  metadata and digest operations for `PARAM.PFD` under `/dev_hdd0/home/`.
  The implementation checks the HMACs for the header and bucket chains
  before returning records and atomically replaces the file on writes.
  A local Windows probe exercised v3 and v4 creation, reopen, colliding
  names, metadata and digest round-trip, and rejection after header, bucket,
  or digest tampering. A separate .NET AES/HMAC check verified the files
  written by the probe. Live XMB sync with this build remains unverified.

## Friends on firmware 4.93

| XMB function | Firmware evidence and verification |
| --- | --- |
| Find, request, accept, cancel, remove | `explore_category_friend.rco` has the request, reply, cancel and remove prompts. Live XMB found a user and submitted a request; PostgreSQL confirmed acceptance. Cancel and remove have server coverage. |
| Profile and avatar | VSH `0x226238` reads `avatarurl`; `explore_category_friend.rco` and `explore_plugin_np.rco` contain the same `tex_Avatar_Default`. `PSN_NATIVE_AVATAR_PATH` can point to that texture converted to a 128×128 PNG. Live XMB downloaded it over HTTPS, wrote `home/00000001/friendim/avatar/Kosmos.png`, and read all 5,736 bytes in `ScePafJob`. Its SHA-256 matched the source PNG. The Friends tile and Profile displayed the default avatar without a spinner. The image is supplied separately from the server build. |
| Online, offline and last sign-in | VSH's presence extension table at `0x6F9010` maps `jabber:x:delay` to the callback at `0x1C55B0`, which parses `stamp`. `0x275EA4` converts the timestamp to calendar fields, and the property write beginning at `0x264394` sets `Person:Common.stat.timeLastUsed`. `explore_plugin.elf` at `0xF65F0` reads it and chooses minutes, hours, days, months or over two years. Reborn sends UTC timestamps for visible offline friends. PostgreSQL and XMPP integration tests passed; live XMB displayed the relative time. |
| Messages and notifications | `friendim_plugin.rco` contains message prompts; `friendml_plugin.rco` defines message listing and deletion. The VSH receive dispatcher distinguishes an omitted outer `type` from explicit `type="normal"`. Live RPCS3 showed notification, body and Received entry, and toggled Protect on that entry. Sent list, unread counts and bulk deletion still need live checks. |
| Block List | `profile_plugin.elf` has separate add/remove block buttons. VSH defines `BlockedPlayer` properties at `0x6885B8` and `jabber:iq:privacy` list operations at `0x6F88D0`. Server tests cover block, unblock and filtering. Live list rendering still needs verification. |
| Players Met | The separate `PlayedPlayer` list includes player ID, communication IDs, title, description, thumbnail and creation time (VSH `0x6882D8`). Persistence from a real game into this list still needs verification. |
| Sort, comment and profile actions | `explore_category_friend.elf` includes `msg_sort`, `msg_comment` and `msg_status`. `profile_plugin.elf` defines profile details, speech balloon, color selection and buttons for messages, chat, games, trophies and relationship actions. VSH also names `friendim/mecomment.dat`. The labels and cache name do not establish how other users receive comment or color changes. |
| Trophy comparison | `friendtrophy_plugin.elf` has separate title and individual trophy comparison pages (`page_friendtrophy_cmp_title`, `page_friendtrophy_cmp_flag`). VSH profile trophy summary is verified separately; live comparison is pending. |
| Game invites, chats and report | `friendim_plugin.rco` contains game/chat invite prompts; `explore_plugin_np.elf` includes `msg_send_grief_report`. VSH names `application/x-ps3-invitedata`, `application/x-ps3-gamedata`, `rt/room#invite`, `rt/joinroom` and the `avchat` presence token. See the protocol traces below for text-chat invitations and the message report request/response. Live game invitations, text/voice chat and reporting remain unverified. |

For a friend card that keeps spinning after the HTTPS download, distinguish the
cached file from its XMB properties. VSH selects `Person:Common.altThumbnail`
at `0x26430C` for relation values 2 and 3, and `Person:Common.thumbnail` at
`0x264338` otherwise. In `profile_plugin.elf`, the branch at `0x101A4` takes
the alternate-thumbnail lookup at `0x101B4` when the preceding buffer is empty.
The avatar plane is `plane_profile_avatar` (referenced at `0x12F74`). A complete
PNG read alone does not establish which property the live card used or whether
the plane received a texture.

Live RPCS3 check, 2026-12-12: the `Kernel` Friends list showed `Kosmos` offline
with the firmware default avatar, no spinner, and `Last Sign-In: 0 Minutes Ago`.
PostgreSQL recorded `Kosmos.last_online_at = 2026-12-12 21:24:27.656896+00`;
the next XMPP bind was at `21:24:32.607963969Z`. The separate Profile screen
also showed the default avatar, with no spinner, level 1 and zero trophies.

Additional protocol and storage paths in 4.93:

- Ordinary incoming messages: `0x1EDEB4` calls the receive dispatcher at
  `0x1BEEA8`. Its table at `0x1BEF08` routes internal type `0` (no outer
  `type` attribute) through `0x1BEF74` to `0x1BE3D4`. That path copies the
  parsed `<body>` into the event argument (`0x1C4128`–`0x1C413C`) and passes
  event `0` to the registered callback (`0x1BE494`, `0x1BE4B4`, `0x1C0508`).
  This is evidence of dispatch, not proof of the XMB popup. Explicit
  `type="normal"` is value `5` (entry `0x6F8D48`) and instead goes through
  `0x1BEF38` to `0x1BE63C`, which passes a different event (`3`, at
  `0x1BE768`). The previously deployed `nativeFetchMessages` sends explicit
  `normal`, so it exercises that second path. The source fix omits `type`
  while retaining `<body>` and `rt/stored` metadata.

  Both receive paths can inspect the Sony extensions. The table at
  `0x6F8F48` maps top-level `<x>` elements by `xmlns`; it clears the output
  slots before scanning (`0x1C3BA0`–`0x1C3BB0`) and permits absent extensions.
  `rt/message` (`0x1C57E0`) reads optional `message_kind` (copies at most
  three bytes, `0x1C5850`–`0x1C5874`) and optional decimal `convert_type`
  (defaults to `-1`, `0x1C5888`–`0x1C58BC`). `rt/content` (`0x1C4638`)
  reads an optional `context` attribute; without a child `<data>` it
  returns success without a decoded attachment (`0x1C46CC`, `0x1C4AF0`).
  When `<data>` has a child, the parser reads its text and optional `name`
  (`0x1C46F4`–`0x1C4738`); the writer emits base64 text (`0x1C6530`,
  `0x1C65E4`). Plain text travels in `<body>`.

  Live RPCS3, 2026-12-12: after deploying the source fix and restarting
  RPCS3, `Kernel` opened an XMPP session and sent `stored/fetch` at
  `22:18:31.659685195Z`. The test row `4` (`Kosmos` to `Kernel`) was
  queued at `22:18:57.086361Z` on the VPS. XMB displayed “A message has
  been received” with `Sender: Kosmos`, then opened the Message screen
  with `PSN Reborn: plain-text delivery test` in the body. The stanza
  carried neither `rt/message` nor `rt/content`. PostgreSQL showed
  `native_message_delivery: 4|t`, written by the `stored/delete` IQ
  handler. This probe queued the message directly in PostgreSQL; the
  integration test separately covers delivery driven by `storeMessage`
  and the server event bus.

  A later live check opened **Friends → Message Box → Received**. The
  test message showed `Kosmos`, its text and local time `14:18`. **Protect**
  added a pin to that entry; selecting the action again removed it.
  XMB also sent a message from `Kernel` to `Kosmos`: the server logged a
  `normal` stanza with a subject and no body at `22:30:31 UTC`; PostgreSQL
  stored message `5` with six characters. This confirms outgoing storage;
  receipt by the other profile was not observed for this message.

- Players Met: `explore_category_friend.elf:0xC9048` names `x-xcb/playedplayer`.
  VSH `0x271620` invokes the XCB interface with the `PlayedPlayer` table;
  `0x272430` sets its communication-ID count. RPCS3's HLE
  `np_handler::add_players_to_history` writes `players_history.yml` instead, so
  successful HLE history calls do not establish that the native XMB table is
  populated. A game encounter followed by an XMB restart is still unverified.
- Text chat: `explore_category_friend.elf:0xC9078` names
  `x-chat/xmlchatroom-manager`. VSH's namespace table at `0x6F92F0` includes
  XMPP MUC, MUC admin/user, and `jabber:x:conference`; `0x6F9328` and
  `0x6F9334` reference Sony's room-invite and join-room extensions. This
  identifies the room protocol separately from ordinary inbox messages.
  VSH passes `query`, `xmlns`, and `rt/lobby#roomcreate` to `0x1DBE38`
  at `0x1DD940`. Its request builder calls `0x1DD648` at `0x1DD960`;
  that helper adds `attribute` and `field` elements (`0x1DD690`,
  `0x1DD730`). The live field values are unverified. The response path
  at `0x1F375C` checks for the same
  `query` namespace before passing `jid` to `0x1F35E0` at `0x1F3798`.
  That helper finds an `identity` child and reads its `jid` attribute
  (`0x1F362C`, `0x1F3664`). A separate
  path at `0x1DCD98` builds `x` with the `rt/openroom` namespace.
  In the **Start Text Chat** run, VPS logged IQ `type=set`, element `query`,
  namespace `http://playstation.net/np/rt/lobby#roomcreate` at
  `2026-12-12T21:34:43.238672019Z`; the old dispatcher returned
  `service-unavailable`. Reborn now reserves a room address for a bound
  XMPP stream and returns `query/identity/@jid` in an IQ result with the
  original request ID. The same request ID reuses the current reservation;
  a new request gets a fresh address. The room domain is Reborn's chosen
  logical domain. This step does not add membership or message routing.
  Server tests passed on a temporary PostgreSQL cluster. Live XMB accepted
  the reply on 2026-12-12: Reborn logged `roomcreate` at `21:45:49.009205462Z`
  and directed presence to the reserved room at `21:45:49.077109483Z`.
  The logging path compares the bare `to` JID against the reservation.
  The presence had neither a `type` nor an `id`; its logged direct children
  were, in order:

  ```xml
  <presence to="ROOM_JID_OR_OCCUPANT_JID">
    <x xmlns="http://jabber.org/protocol/muc"/>
    <x xmlns="http://playstation.net/np/rt/joinroom"/>
    <x xmlns="http://playstation.net/np/rt/profile"/>
  </presence>
  ```

  This is a top-level sketch: the trace does not include child contents,
  extra attributes, or the resource part of `to`. VSH's create-result
  handler `0x1DE468` passes the response to `0x1F3720` at `0x1DE5BC` and
  returns the parsed JID through its output argument; it does not send a
  join stanza itself. The separate presence builder at `0x1DCCE8` adds
  optional `rt/openroom`, `rt/profile`, and MUC; its extension order differs
  from this live join. The live presence is stronger evidence for the
  text-chat path than that builder alone. On the receive side, VSH looks
  for `x` in the MUC user namespace (`0x1D8CE4`–`0x1D8D18`) and parses
  its child at `0x1D8D54`; the parser at `0x1F3EDC` searches for `jid`.
  That caller selects parser mode 2, which also requires `affiliation`
  (`0x1F3FF8`); the accepted values in that branch are `owner` and `none`
  (`0x1F4040`, `0x1F4088`). The creator reply already sends `owner`.
  The separate path at `0x1D8AC4` checks `status/@code` for `307`.
  Reborn now replies to the creator's join with MUC self-presence from
  `room/nick`, an `item` with the bound JID, and standard MUC code `110`.
  Code `110` is part of the server's MUC reply; its effect in XMB is not
   yet verified. Reborn tracks the creator's occupant address on the stream
   and clears it on leave, replacement, or disconnect. Other participants,
   invitation authorization, and message routing remain unimplemented.
   Static invite mapping: the room operation at `0x1D166C` calls the
   builder at `0x1DCECC` through table entry `0x6F9414` (call at
   `0x1D1880`). The builder adds `x` in `muc#user` at `0x1DCFC0`,
   then adds its `invite` child with a `to` attribute at `0x1DD03C`.
   It adds a `reason` child at `0x1DD0E4`, `0x1DD294`, or `0x1DD2BC`,
   depending on the supplied text. One branch adds
   `<slot type="private"/>` as another child of `x` (`0x1DD198`).
   The builder also calls the Sony `rt/profile` extension builder at
   `0x1DD1C4` and conditionally adds a top-level `rt/stored` `x` at
   `0x1DD214`.

   Outbound envelope: VSH serializes this operation as `<message>` with
   no `type` attribute, addressed to the JID stored on the room record.
   The invitee's JID is the separate `invite/@to`. The room handle lookup
   (`0x1D192C`, `0x1D6380`) supplies the JID at room-record offset `0x18`;
   `0x1D1954` copies it into the stanza's destination at offset `0x10`.
   The serializer formats its node and domain and retains any nonempty
   resource (`0x1F06BC`, `0x1F06F4`, `0x1F7D08`), then writes `to`
   (`0x1F0718`, string at `0x6F9768`). Static inspection establishes the
   JID source, but a live capture still needs to show whether the stored
   room JID has a resource in this XMB flow.

   The invite caller zeroes the type argument at `0x1D185C`; the builder
   loads it at `0x1DCEF0`, and `0x1C348C` stores it in the stanza at
   offset `0x24`. `0x1F07E4` skips the `type` attribute when this field
   is zero. The builder's separate value `9` (`0x1DCF18`) is written
   into the `rt/profile` input object, not the outer stanza type.
   The queued operation dispatches through `0x1D4C54`, `0x1C87A0`, and
   `0x1CDF78`; `0x1F0CBC` creates the `message` root (string at
   `0x6F9760`), `0x1F0D88` copies the builder's extensions under it, and
   `0x1CDFA4` passes the serialized XML to the send queue (`0x1CDCA4`).

   Incoming invite (static, firmware 4.93): the classifier requires the
   normal message class (internal type `0`, `0x1DF074`–`0x1DF0C8`) and a
   direct `<x xmlns="http://jabber.org/protocol/muc#user">` containing
   `<invite>` (`0x1F343C`, `0x1F3478`). This returns class `1`
   (`0x1F34A8`); `<decline>` returns class `2`. Class `1` reaches the
   invite decoder at `0x1D55E0`, `0x1D6034`, and `0x1DF014`. On success,
   the dispatcher calls the registered callback with event `0x800E`
   (`0x1D5608`–`0x1D5620`).

   The decoder takes the room identity from the outer `message/@from`
   JID (`0x1D601C`–`0x1D6028`). It reads the inviter from `invite/@from`,
   not `invite/@to`: the attribute lookup at `0x1F3080` must find it,
   then `0x1F30B4` parses the JID and `0x1F30CC` converts it to a PSN
   identity. That conversion requires a node of 1–16 bytes and parses
   the Sony domain at `0x1F90A8`; the domain parser checks for the
   `playstation.net` suffix (`0x1F8E50`, string at `0x681AA0`).
   `<password>` under the MUC `x` is optional (`0x1F30F4`–`0x1F3168`).
   The top-level `rt/profile` extension is read when present
   (`0x1F2FC4`); its absence returns success from the profile parser
   (`0x1F2AF0`–`0x1F2AFC`). Neither `rt/room#invite` nor
   `jabber:x:conference` is required by this invite classifier. Live
   delivery, the XMB notification, and joining from it remain unverified.
   Live run on Windows: RPCS3 logged `SceNpMatching2Send` resolving
  `agent-22001.ww.np.matching.playstation.net` at `0:23:00.009585`, then
  attempting TCP port 3478. `SceNpMatching2Recv` hit `SYS_NET_EOPNOTSUPP`
  at VSH `0x1D718` and closed the socket; the next attempts repeated the
  failure. No new chat IQ reached Reborn. VSH's URL builder at `0x2215C0`
  uses `/matching/` and `-matching.xml`; the XML parser at `0x219BD0`
  looks up `agent-fqdn`.
   The URL builder at `0x2215C0`–`0x2216F8` combines the strings at
   `0x683318`, `0x683360`, `0x683288`, `0x6833D8`, `0x6833B8`, and
   `0x6833C8` with the region and the same formatted title ID twice:
   `http://static-resource.<region>.community.playstation.net/np/resource/title/<title>/matching/<title>-matching.xml`.
   The title ID and route actually used by **Start New Chat → Text Chat**
   still need a live trace. Receipt of a room-create IQ in the earlier run
   shows that its Matching2 socket failure did not prevent that XMPP request.
  In the traced **Start Text Chat** run, XMB displayed `8002242D`. At
  `0:01:00.038507`, VSH `0x1D718` called `recvfrom` on TCP socket 79 with
  `len=1, flags=0x40` (`SYS_NET_MSG_WAITALL`); RPCS3 reported
  `SYS_NET_EOPNOTSUPP` 33 microseconds later and closed the socket.
  Windows loopback reproduced Winsock error 10045 with the same one-byte
  read and `MSG_WAITALL` on a nonblocking TCP socket. With flags zero, it
  returned one byte when data was queued, `WSAEWOULDBLOCK` when empty, and
   EOF after shutdown. The RPCS3 source fix skips the Winsock flag only for
   one-byte stream reads; a live chat test with a rebuilt emulator is pending.
   The next attempt also displayed `8002242D`. The runtime logged the same
   one-byte `recvfrom` at `0:32:59.905923` and `EOPNOTSUPP` 24 microseconds
   later. The VPS had an established XMPP connection and had processed its
   `stored/fetch` at `21:56:14 UTC`, but logged no room-create IQ or join
   during this attempt.
- Grief report for a message (VSH 4.93, static trace):
  - Live XMB exposes **Grief Report** in the Received message's options
    and opens the disclosure screen. The probe stopped at that screen.
  - Discovery builds `GET http://static-resource.<region>.community.playstation.net/np/resource/report/report-status.xml`
    (`0x223124`–`0x2231C0`, `0x2232DC`–`0x223330`). The discovery
    parser selects `npreport`, checks `status` (`alive` is the success
    branch), then looks up `report-fqdn` (`0x2192FC`–`0x219300`,
    `0x2194A4`–`0x2194F8`, `0x225CC8`–`0x225D34`, `0x219564`–`0x219574`).
    The submit path selects request `0x32` (`0x21A688`–`0x21A694`)
    and builds `POST https://<report-fqdn>/report/sec/send_griefreport`
    (`0x2231C4`–`0x22323C`, `0x22367C`–`0x2236C0`).
  - The request builder (`0x21A974`) creates XML with root `npgrief`
    (`0x21AA74`–`0x21AA8C`). It emits `ticket` and `ticketjid`
    (`0x21AAE4`–`0x21AB18`), `psid` with `type="open"`
    (`0x21AB68`–`0x21AB90`), and a `report` child with `category="IM"`
    (`0x21AF88`–`0x21AFD0`). The `report` contains `reason`, `source`,
    `dest`, `messagedate`, `messageid`, `title`, and `body`
    (`0x21AC1C`–`0x21AD98`). `attachment` with a `size` attribute is
    conditional (`0x21ADA4`–`0x21AE38`). For `messagedate`, VSH uses a
    formatter with a zero timezone offset, which writes a UTC `Z` suffix
    (`0x21ACB4`–`0x21ACE4`, `0x5D29EC`–`0x5D2A04`). These are
    fields emitted by VSH; which fields the service requires is unverified.
  - After reading the response (`0x21A818`–`0x21A828`), VSH calls the
    shared result parser `0x226640` with `npgrief` (`0x21A838`–`0x21A844`).
    The parser selects `result` beneath that element, checks that its
    text has length 2, and converts it in base 16 (`0x226668`–`0x226710`).
    Zero succeeds, so `<npgrief><result>00</result></npgrief>` matches
    that success branch. A nonzero value through `0xFF` maps to
    `0x8002A400 + value`; a missing element, wrong text length, or value
    above `0xFF` returns `0x8002A10B`. Live XMB submission and moderation
    behavior remain unverified.
