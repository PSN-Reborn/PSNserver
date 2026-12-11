# Local Windows setup

Go is not required. Use a prebuilt GitHub Actions artifact or release ZIP.

1. Install PostgreSQL locally. Bind PostgreSQL to loopback only.
2. Create database and role using local PostgreSQL administration tools.
3. Copy `.env.example` to `.env` and set `PSN_DATABASE_URL`.
4. Run `scripts/start-local.ps1 -Migrate` to explicitly apply migrations, then start in foreground. Subsequent starts can omit `-Migrate`.
5. Verify `Invoke-RestMethod http://127.0.0.1:8080/readyz`.

Startup refuses missing database configuration, unreachable PostgreSQL, occupied listen address, or pending schema changes. Scripts do not alter firewall or terminate unrelated processes.
