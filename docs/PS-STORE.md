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

Reborn currently implements `/native/store/crGuestSess.action` and
`/native/store/delSess.action`. These routes do not establish a Swordfish
session. The request fields, response schema, and catalog routes still need
client evidence before implementing an authenticated Store session.

## Remaining checks

1. Determine the guest TLS outcome and the Swordfish session contract.
   Record field names and response schema without tickets, credentials,
   cookie values, or personal data.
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
