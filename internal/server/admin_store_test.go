package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStorePackageLifecycle(t *testing.T) {
	dsn := os.Getenv("PSN_DATABASE_URL")
	if dsn == "" {
		t.Skip("PSN_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	base, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	name := fmt.Sprintf("store_http_%d", time.Now().UnixNano())
	if _, err := base.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer base.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	const actor = "00000000-0000-0000-0000-000000000001"
	const token = "store-http-fixture"
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,online_id,online_id_normalized,email,email_normalized,password_hash,display_name,administrator)
		VALUES($1,'fixture','fixture','fixture@example.invalid','fixture@example.invalid','unused','Fixture',true)`, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sessions(id,user_id,token_hash,client_id,expires_at)
		VALUES('00000000-0000-0000-0000-000000000002',$1,$2,'fixture',now()+interval '1 hour')`, actor, auth.TokenHash(token)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := &server{db: pool, cfg: config.Config{StorePackageDir: dir}}
	mux := http.NewServeMux()
	s.registerAdminPanel(mux)
	handler := requestLimit(mux)
	request := func(method, path, bearer, media, byteRange string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r = r.WithContext(ctx)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		r.Header.Set("Content-Type", media)
		r.Header.Set("Range", byteRange)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	const id = "UP0000-NPUB12345_00-TESTPACKAGE00000"
	const upload = "/v1/admin/store/packages?title=Fixture&category=Demos"
	const entry = "/v1/admin/store/packages/" + id
	const download = "/v1/store/packages/" + id
	const catalog = "/v1/store/catalog?q=fix&category=Demos"
	const pkgType = "application/octet-stream"
	const jsonType = "application/json"
	pkg := make([]byte, (1<<20)+256)
	copy(pkg, "\x7fPKG\x80\x00\x00\x01")
	binary.BigEndian.PutUint64(pkg[24:32], uint64(len(pkg)))
	binary.BigEndian.PutUint64(pkg[32:40], 192)
	binary.BigEndian.PutUint64(pkg[40:48], 32)
	copy(pkg[48:96], id)
	request("POST", upload, "", pkgType, "", pkg, http.StatusUnauthorized)
	request("POST", upload, token, pkgType, "", pkg[:len(pkg)-1], http.StatusBadRequest)
	uploaded := request("POST", upload, token, pkgType, "", pkg, http.StatusCreated)
	if !strings.Contains(uploaded.Body.String(), fmt.Sprintf("%x", sha256.Sum256(pkg))) {
		t.Fatal("upload response lacks package digest")
	}
	request("POST", upload, token, pkgType, "", pkg, http.StatusConflict)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one stored draft: %v, %v", files, err)
	}
	request("GET", download, "", "", "", nil, http.StatusNotFound)
	draft := request("GET", catalog, "", "", "", nil, http.StatusOK)
	if draft.Body.String() != "[]" {
		t.Fatal("draft exposed in catalog")
	}
	request("PATCH", entry, token, jsonType, "", []byte(`{"published":true}`), http.StatusNoContent)
	published := request("GET", catalog, "", "", "", nil, http.StatusOK)
	if !strings.Contains(published.Body.String(), id) {
		t.Fatal("published package missing from filtered catalog")
	}
	partial := request("GET", download, "", "", "bytes=0-7", nil, http.StatusPartialContent)
	if !bytes.Equal(partial.Body.Bytes(), pkg[:8]) {
		t.Fatal("download changed package bytes")
	}
	request("PATCH", entry, token, jsonType, "", []byte(`{"published":false}`), http.StatusNoContent)
	request("GET", download, "", "", "", nil, http.StatusNotFound)
	var audited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE actor_id=$1 AND reason=$2`, actor, id).Scan(&audited); err != nil || audited != 3 {
		t.Fatalf("store audit count: %d, %v", audited, err)
	}
}
