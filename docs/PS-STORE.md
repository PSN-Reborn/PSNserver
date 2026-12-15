# PS3 Store compatibility

## XMB launch on 4.93

The standalone Store title is `NPIA00025`. The observed installation reports
`APP_VER=01.26`. Opening the Store tile from XMB boots its `EBOOT.BIN` and
shows a system dialog offering version 1.28. The installed `PARAM.SFO` still
reports `01.26`; neither download nor installation is confirmed.

Observed with RPCS3 `2497346a173dc82333a4024ddb19c8ea63511cac`, Windows EXE
SHA-256 `66A59715AC9811D232578BC5AFF08AEDB6AFDE8703223A5ACE0F03EC512803AE`.
During this run `SceGameUpdateInfoServiceMain` looked up
`a0.ww.np.dl.playstation.net`. Store `HttpThread` also looked up
`sf.prod.sonyentertainmentnetwork.com`, and the XMB `NewStore ImageDownloader`
looked up `nsx.np.dl.playstation.net`. These are DNS observations; they do
not identify a successful catalog request or establish which routes Reborn
needs to implement.

## Remaining checks

1. Confirm the system update dialog. Record the package download, staging
   writes, final `NPIA00025/PARAM.SFO` version, and return to XMB separately.
2. Relaunch Store from the XMB tile. Record host, path template, status and
   visible result for catalog requests. Keep update and static resource
   traffic distinct from catalog traffic.
3. Run the Minecraft 1.84 Store entry separately. `newstore_plugin.sprx`
   in 4.93 contains both `InGameProductBrowse` and `StoreBrowse`; only a
   live trace can establish which flow Minecraft uses.
4. Build the first Reborn catalog response against the observed client
   format. Verify that the stock UI displays an item and can open its
   details. Omit session tickets, credentials and personal data from traces.
