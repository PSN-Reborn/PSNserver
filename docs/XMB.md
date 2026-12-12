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
| Self profile | [OpenPak community wire notes](https://github.com/openpak/np-community/blob/85c6bed351d9498d5fbb496cc908b90389b201e0/docs/protocol.md) | `POST /basic_view/sec/get_self_profile` returns the current PostgreSQL profile after checking the ticket, account status and account epoch. RPCS3 with the 4.93 Reborn patch reached this route over HTTPS; the live ticket was rejected. Profile display is unverified. |
| Public profiles and background updates | [OpenPak community wire notes](https://github.com/openpak/np-community/blob/85c6bed351d9498d5fbb496cc908b90389b201e0/docs/protocol.md) | Public lookup returns active public profiles only. Ticket-authenticated playtime, console-info and media-info acknowledgements do not store telemetry. |
| XMPP and friends | [OpenPak community](https://github.com/openpak/np-community/blob/85c6bed351d9498d5fbb496cc908b90389b201e0/docs/protocol.md) | Optional `PSN_NATIVE_XMPP_ADDR` serves direct TLS, ticket SASL, bind/session, roster reads, friend subscription changes, presence, and text messages. Stored fetch and subsequent polls replay eligible messages from PostgreSQL. Attachments are not supported. |
| Trophies | [OpenPak trophy XML](https://github.com/openpak/np-trophy/blob/044d71b2fb53bac1489dfd2077129aa8c6ea2944/native/trophy.go) | Native XML sync uses the PostgreSQL catalog, preserves first-unlock dates, and rolls back on unknown definitions or grade mismatches. Reads apply profile visibility and blocks. The summary returns counts; the other three read routes return empty lists, matching the available public implementation. |
| Update and Matching2 discovery | [OpenPak account/community wire notes](https://github.com/openpak/np-account/blob/e654479d4613c113ca7cf36a79fc3f6f6582c28c/docs/protocol.md) | PS3 update list and signed maintenance responses for trophy and Matching2 resources. No firmware image or Matching2 agent is advertised. |

RPCN's custom transport is separate from native XMB traffic. A passing HTTP replay does not prove that the client can reach the gateway, trust its TLS endpoint, or complete sign-in. Verify those separately with an authorized PS3 or XMB environment before publishing any compatibility claim.

RPCS3 acceptance uses the [Pier procedure](RPCS3-ACCEPTANCE.md). Upstream RPCS3
does not provide this native XMB path.
