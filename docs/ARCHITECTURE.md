# Architecture

Single Go process. `cmd/psnserver` owns lifecycle and dependency startup. `internal/server` owns HTTP routing and request validation. `internal/auth` owns password and token primitives. `internal/database` owns PostgreSQL pool and migration execution. SQL migrations are embedded into the binary.

PostgreSQL remains source of truth. Access tokens are opaque random values; only SHA-256 verifiers persist. Passwords use Argon2id. Startup refuses pending or incompatible schema, except explicit `psnserver migrate`.
