# Shared game services

Matching2 and Ranking Discovery support multiple NP communication IDs without
per-game HTTP handlers. Configure the server with comma-separated lists:

```
PSN_MATCHING_DISCOVERY_TITLES=NPWR00001_00,NPWR00002_00
PSN_RANKING_DISCOVERY_TITLES=NPWR00002_00
```

These are illustrative IDs, not verified compatible games. Each list defaults
to `NPWR05636_00` for compatibility with the existing deployment. An explicit
list replaces that default. Matching and Ranking are enabled independently.
Host, port and signing-key requirements still apply. Unlisted titles return
signed maintenance resources. Resource names must match their title ID.

Provision the same titles in the shared Matching2 and Score backends before
advertising them. Their title registries, credential validation, board policies
and data namespaces remain authoritative. Discovery configuration alone does
not provision a game or demonstrate native-client compatibility.

Next integration steps:

1. Use one title registry to generate Discovery and backend configuration.
2. Verify cross-title room, invitation and leaderboard isolation end to end.
3. Validate the shared TLS routes and native PS3 callback delivery.
4. Test multiple games using their normal service discovery, without per-title
   endpoint patches. Record compatibility by service, not just by title.

Automatic enrollment of unknown games is not implemented. Neither a title ID
nor its first request establishes the required board policy or service support.
Publisher-specific game servers remain separate integrations.
