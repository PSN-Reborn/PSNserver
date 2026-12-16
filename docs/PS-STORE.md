# PS3 Store compatibility

## XMB launch on 4.93

The standalone Store title is `NPIA00025`. Opening its XMB tile on `01.26`
offered the system update to `01.28`. RPCS3 `20d4b8845` downloaded and
installed the update; `PARAM.SFO` then reported `APP_VER=01.28` and
`VERSION=01.28`. A cold boot reopened it from XMB without another update prompt.

The update service looked up `a0.ww.np.dl.playstation.net`. XMB image
downloads used `nsx.np.dl.playstation.net`. Keep these flows separate from
the standalone Store session and catalog.

## Store 01.28 startup

On RPCS3 `6689d2def`, XMB displayed `Signed in`. Store opened from the tile,
drew Search and Cart, then displayed `Guest` and a maintenance dialog.
The Store process contained the following URLs and prepared request metadata:

| Host | Path | Evidence |
| --- | --- | --- |
| `sf.prod.sonyentertainmentnetwork.com` | `/macross/ps3/appcache/1.28/{resource}` | URL in Store memory; method and response unconfirmed |
| `sf.e1-np.sonyentertainmentnetwork.com` | `/kamaji/api/swordfish/00_09_000/user/session` | URL and HTTP `POST` request line in Store memory; `Content-Type: application/x-www-form-urlencoded` |

The prepared request does not establish successful TLS or an HTTP response.
A separate Windows HTTPS probe to the session URL stopped at certificate
verification (`SEC_E_UNTRUSTED_ROOT`). That result does not establish the
guest TLS outcome or the cause of the maintenance dialog.

The Store `HttpThread` also reads `USRDIR/SSL/ca-bundle.crt`, which lacks
ISRG Root X1. A host-side probe using that bundle failed issuer verification
against `psn.lcereborn.xyz`. With ISRG Root X1 from the firmware's
`CA_LIST.cer`, separate probes verified the Reborn certificate chain and
hostname over TLS 1.2 and 1.3. Guest verification against Reborn is pending.

Reborn's `/native/store/crGuestSess.action` and `/native/store/delSess.action`
are separate from the Swordfish session.

### Installed client contract

The following comes from the authenticated blocks of the installed 01.28
scripts under `USRDIR/AppCacheGroup_00`, inspected offline:

| Source | Behavior |
| --- | --- |
| `KamajiAuth.js` | Requests NP ticket version `4.0` for `IP9100-NPIA00031_00` and URL-encodes its standard Base64 representation. |
| `Kamaji.js` (session) | Posts `ticket` and optional `duid`; the feature-gated OAuth flow instead sends `token`. The guest form sends `country_code`, `language_code`, and `date_of_birth`. |
| `FeatureFlagManager.js`, `Kamaji.js` (OAuth), `NP.js` | `oauth-session` defaults to enabled. When the native PS3 authorization-code APIs are available, the OAuth flow calls `getPS3AuthCode` and `getOauthTokenFromAuthCode`. The prepared HTTP request in guest memory did not identify the form used in the observed run. |
| `KamajiSession.js`, `NP.js` | On PS3 the regular session requires an eligible NP environment (or explicit credential configuration) and `engine.np.hasAccount`. Otherwise the client uses the guest form. XMB sign-in alone does not identify which form was submitted. |
| `Kamaji.js` (session response) | Reads `sessionUrl`, `accountId`, `onlineId`, `age`, `account_type`, `country`, `language`, `timestamp`, and optional `currencies`. |
| `Kamaji.js` (profile, stores) | Requests `user/profile` and `user/stores` relative to `sessionUrl`. Reads `onlineid` or `onlinename` from the profile, and `base_url` and `root_url` from stores. |
| `Kamaji.js` (search) | Replaces `container` with `tumbler` in `root_url` and appends the search term to that URL, replacing `%20` with `_`. Sends `start`, optional `size`, repeated `mode`, and `suggested_size`. |

Reborn implements the signed-ticket session and profile on its configured
HTTPS host. It checks the ticket signature, service, expiry and active account
epoch. The session uses a host-only secure cookie and expires with the ticket.
The US/en bootstrap is a provisional storefront default. Cookie handling by
Store 01.28 and the OAuth and guest variants remain unverified.

## Remaining checks

1. Determine the guest TLS outcome and verify that Store can use the Reborn
   HTTPS endpoint and retain its session cookie. Record status and field
   names without tickets, credentials, cookie values, or personal data.
2. Verify a Reborn-authenticated session in Store, then capture the catalog
   requests and verify browsing, search, and item details in the stock UI.
3. Verify an authorized free download and install, download history,
   recovery after network errors, and sign-in after reopening Store.
4. Run the Minecraft 1.84 Store entry separately. `newstore_plugin.sprx`
   in 4.93 contains both `InGameProductBrowse` and `StoreBrowse`; only a
   live trace can establish which flow Minecraft uses.

## Reborn catalog and administration

Set `PSN_STORE_PACKAGE_DIR` to a pre-created persistent directory writable
only by the server account. Apply migration `027_store_packages.sql` and
include the directory in backups with the database. When using a reverse
proxy, allow the desired upload size on `POST /v1/admin/store/packages`
and stream the request to the backend. The application limit is 16 GiB.

In `/admin`, open **PlayStation Store**. Upload a retail PS3 `.pkg` with
a title, category, and optional description. Uploads start as drafts.
Publish only redistributable packages intended for unrestricted download.
Publication exposes the package in `GET /v1/store/catalog` and enables
HTTP Range downloads. Unpublishing removes both. The upload checks the
package header and length, records SHA-256, and stores the original bytes.
Console signature and license checks still apply when installing or running.

The Reborn catalog API is available to web clients. Store 01.28 still
requires Swordfish session and catalog responses before its UI can use it.
