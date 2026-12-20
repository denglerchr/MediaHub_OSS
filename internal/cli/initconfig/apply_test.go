package initconfig_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"mediahub_oss/internal/cli/initconfig"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
)

type mockRepo struct {
	repository.Repository
	users                  map[string]repository.User
	databases              []repository.Database
	permissions            []repository.UserPermissions
	getDatabasesFunc       func(ctx context.Context) ([]repository.Database, error)
	createDatabaseFunc     func(ctx context.Context, db repository.Database) (repository.Database, error)
	acquireLockFunc        func(ctx context.Context, lockName, ownerID string, ttl time.Duration) (bool, error)
	releaseLockFunc        func(ctx context.Context, lockName, ownerID string) (bool, error)
	setUserPermissionsFunc func(ctx context.Context, permissions repository.UserPermissions) error
}

func newMockRepo() *mockRepo {
	return &mockRepo{
		users:     make(map[string]repository.User),
		databases: make([]repository.Database, 0),
	}
}

func (m *mockRepo) AcquireLock(ctx context.Context, lockName, ownerID string, ttl time.Duration) (bool, error) {
	if m.acquireLockFunc != nil {
		return m.acquireLockFunc(ctx, lockName, ownerID, ttl)
	}
	return true, nil
}

func (m *mockRepo) ReleaseLock(ctx context.Context, lockName, ownerID string) (bool, error) {
	if m.releaseLockFunc != nil {
		return m.releaseLockFunc(ctx, lockName, ownerID)
	}
	return true, nil
}

func (m *mockRepo) GetDatabases(ctx context.Context) ([]repository.Database, error) {
	if m.getDatabasesFunc != nil {
		return m.getDatabasesFunc(ctx)
	}
	return m.databases, nil
}

func (m *mockRepo) CreateDatabase(ctx context.Context, db repository.Database) (repository.Database, error) {
	if m.createDatabaseFunc != nil {
		return m.createDatabaseFunc(ctx, db)
	}
	db.ID = ulid.MustParse("01HGFB9Z5W7ABCDEFGHJKMNPQR")
	m.databases = append(m.databases, db)
	return db, nil
}

func (m *mockRepo) GetUserByUsername(ctx context.Context, username string) (repository.User, error) {
	u, ok := m.users[username]
	if !ok {
		return repository.User{}, customerrors.ErrNotFound
	}
	return u, nil
}

func (m *mockRepo) CreateUser(ctx context.Context, user repository.User) (repository.User, error) {
	user.ID = ulid.MustParse("01HGFB9Z5W7ABCDEFGHJKMNPQS")
	m.users[user.Username] = user
	return user, nil
}

func (m *mockRepo) SetUserPermissions(ctx context.Context, permissions repository.UserPermissions) error {
	m.permissions = append(m.permissions, permissions)
	if m.setUserPermissionsFunc != nil {
		return m.setUserPermissionsFunc(ctx, permissions)
	}
	return nil
}

func TestApply_RedactsPasswordsForExistingAndNewUsers(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	t.Run("redacts passwords when users already exist", func(t *testing.T) {
		repo := newMockRepo()
		repo.users["alice"] = repository.User{
			ID:       ulid.MustParse("01HGFB9Z5W7ABCDEFGHJKMNPQT"),
			Username: "alice",
		}

		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "init.toml")
		initialTOML := `
[[user]]
name = "alice"
is_admin = false
password = "AliceSecretPassword"
`
		if err := os.WriteFile(configFile, []byte(initialTOML), 0644); err != nil {
			t.Fatalf("failed to write test toml: %v", err)
		}

		cfg, err := initconfig.ParseInitConfig(configFile)
		if err != nil {
			t.Fatalf("failed to parse init config: %v", err)
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, configFile); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		// In memory check
		if cfg.Users[0].Password != "" {
			t.Errorf("expected in-memory password to be empty, got %q", cfg.Users[0].Password)
		}

		// On disk check
		content, err := os.ReadFile(configFile)
		if err != nil {
			t.Fatalf("failed to read modified config file: %v", err)
		}
		if strings.Contains(string(content), "AliceSecretPassword") {
			t.Errorf("config file on disk still contains plaintext password: %s", string(content))
		}

		var parsedAfter initconfig.InitConfig
		if _, err := toml.Decode(string(content), &parsedAfter); err != nil {
			t.Fatalf("failed to decode rewritten toml: %v", err)
		}
		if len(parsedAfter.Users) != 1 || parsedAfter.Users[0].Password != "" {
			t.Errorf("expected rewritten config user password to be empty, got %+v", parsedAfter.Users)
		}
	})

	t.Run("redacts passwords in mixed scenario (new and existing users)", func(t *testing.T) {
		repo := newMockRepo()
		repo.users["alice"] = repository.User{
			ID:       ulid.MustParse("01HGFB9Z5W7ABCDEFGHJKMNPQT"),
			Username: "alice",
		}

		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "init.toml")
		initialTOML := `
[[user]]
name = "alice"
is_admin = false
password = "AlicePassword"

[[user]]
name = "bob"
is_admin = true
password = "BobPassword"
`
		if err := os.WriteFile(configFile, []byte(initialTOML), 0644); err != nil {
			t.Fatalf("failed to write test toml: %v", err)
		}

		cfg, err := initconfig.ParseInitConfig(configFile)
		if err != nil {
			t.Fatalf("failed to parse init config: %v", err)
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, configFile); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		for _, u := range cfg.Users {
			if u.Password != "" {
				t.Errorf("expected in-memory password for %s to be empty, got %q", u.Name, u.Password)
			}
		}

		content, err := os.ReadFile(configFile)
		if err != nil {
			t.Fatalf("failed to read modified config file: %v", err)
		}
		if strings.Contains(string(content), "AlicePassword") || strings.Contains(string(content), "BobPassword") {
			t.Errorf("config file on disk still contains plaintext passwords: %s", string(content))
		}
	})
}

func TestParseInitConfig_CreatePreview(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "init_preview.toml")
	tomlData := `
[[database]]
name = "ImageDB"

[database.config.image]
create_preview = true
auto_conversion = "jpeg"

[database.config.audio]
allowed = false
`
	if err := os.WriteFile(configFile, []byte(tomlData), 0644); err != nil {
		t.Fatalf("failed to write test toml: %v", err)
	}

	cfg, err := initconfig.ParseInitConfig(configFile)
	if err != nil {
		t.Fatalf("ParseInitConfig failed: %v", err)
	}

	if len(cfg.Databases) != 1 {
		t.Fatalf("expected 1 database, got %d", len(cfg.Databases))
	}

	repoCfg, err := cfg.Databases[0].Config.ToRepoConfig()
	if err != nil {
		t.Fatalf("ToRepoConfig failed: %v", err)
	}
	if !repoCfg.Image.Allowed || !repoCfg.Image.CreatePreview || repoCfg.Image.AutoConversion != "image/jpeg" {
		t.Errorf("unexpected Image config: %+v", repoCfg.Image)
	}
	if repoCfg.Audio.Allowed || !repoCfg.Video.Allowed || !repoCfg.Generic.Allowed {
		t.Errorf("unexpected default/override config: audio=%+v video=%+v generic=%+v", repoCfg.Audio, repoCfg.Video, repoCfg.Generic)
	}

	// Unknown TOML key (e.g. legacy content_type) is rejected by ParseInitConfig
	badTOML := filepath.Join(tmpDir, "init_bad_key.toml")
	if err := os.WriteFile(badTOML, []byte("[[database]]\nname = \"Bad\"\ncontent_type = \"image\"\n"), 0644); err != nil {
		t.Fatalf("failed to write bad toml: %v", err)
	}
	if _, err := initconfig.ParseInitConfig(badTOML); err == nil {
		t.Errorf("expected ParseInitConfig to reject unknown TOML key content_type")
	}

	// Cross-type auto_conversion rejected by ToRepoConfig
	badConvCfg := initconfig.InitDatabaseConfig{
		Image: initconfig.InitMediaTypeConfig{AutoConversion: "audio/mpeg"},
	}
	if _, err := badConvCfg.ToRepoConfig(); err == nil {
		t.Errorf("expected ToRepoConfig to reject audio/mpeg on image")
	}
}

func TestApply_AccountType(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	t.Run("default account_type when omitted is local", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Users: []initconfig.InitUser{
				{
					Name:     "default_user",
					Password: "ValidPassword123",
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		user, exists := repo.users["default_user"]
		if !exists {
			t.Fatalf("expected user default_user to be created")
		}
		if user.AccountType != repository.AccountTypeLocal {
			t.Errorf("expected AccountTypeLocal (0), got %v", user.AccountType)
		}
		if user.PasswordHash == "" || user.PasswordHash == "SERVICE_ACCOUNT_NO_LOGIN" {
			t.Errorf("expected bcrypt password hash, got %q", user.PasswordHash)
		}
	})

	t.Run("explicit local account_type", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Users: []initconfig.InitUser{
				{
					Name:        "local_user",
					AccountType: "local",
					Password:    "ValidPassword123",
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		user, exists := repo.users["local_user"]
		if !exists {
			t.Fatalf("expected user local_user to be created")
		}
		if user.AccountType != repository.AccountTypeLocal {
			t.Errorf("expected AccountTypeLocal (0), got %v", user.AccountType)
		}
	})

	t.Run("service_account without password creates service account with SERVICE_ACCOUNT_NO_LOGIN", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Users: []initconfig.InitUser{
				{
					Name:        "sa_user",
					AccountType: "service_account",
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		user, exists := repo.users["sa_user"]
		if !exists {
			t.Fatalf("expected user sa_user to be created")
		}
		if user.AccountType != repository.AccountTypeService {
			t.Errorf("expected AccountTypeService (1), got %v", user.AccountType)
		}
		if user.PasswordHash != "SERVICE_ACCOUNT_NO_LOGIN" {
			t.Errorf("expected PasswordHash 'SERVICE_ACCOUNT_NO_LOGIN', got %q", user.PasswordHash)
		}
	})

	t.Run("service_account with password sets SERVICE_ACCOUNT_NO_LOGIN and redacts password", func(t *testing.T) {
		repo := newMockRepo()
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "init.toml")
		initialTOML := `
[[user]]
name = "sa_with_pw"
account_type = "service_account"
password = "ShouldBeRedacted"
`
		if err := os.WriteFile(configFile, []byte(initialTOML), 0644); err != nil {
			t.Fatalf("failed to write test toml: %v", err)
		}

		cfg, err := initconfig.ParseInitConfig(configFile)
		if err != nil {
			t.Fatalf("failed to parse init config: %v", err)
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, configFile); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		user, exists := repo.users["sa_with_pw"]
		if !exists {
			t.Fatalf("expected user sa_with_pw to be created")
		}
		if user.AccountType != repository.AccountTypeService {
			t.Errorf("expected AccountTypeService (1), got %v", user.AccountType)
		}
		if user.PasswordHash != "SERVICE_ACCOUNT_NO_LOGIN" {
			t.Errorf("expected PasswordHash 'SERVICE_ACCOUNT_NO_LOGIN', got %q", user.PasswordHash)
		}

		content, err := os.ReadFile(configFile)
		if err != nil {
			t.Fatalf("failed to read config file: %v", err)
		}
		if strings.Contains(string(content), "ShouldBeRedacted") {
			t.Errorf("expected password to be redacted from file, got: %s", string(content))
		}
	})

	t.Run("local account with empty password is not created", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Users: []initconfig.InitUser{
				{
					Name:        "empty_pw_user",
					AccountType: "local",
					Password:    "",
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		if _, exists := repo.users["empty_pw_user"]; exists {
			t.Errorf("expected local user with empty password to not be created")
		}
	})

	t.Run("oidc account_type is rejected", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Users: []initconfig.InitUser{
				{
					Name:        "oidc_user",
					AccountType: "oidc",
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		if _, exists := repo.users["oidc_user"]; exists {
			t.Errorf("expected oidc user to not be created via init_config")
		}
	})

	t.Run("invalid account_type is rejected", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Users: []initconfig.InitUser{
				{
					Name:        "invalid_user",
					AccountType: "superuser",
					Password:    "password123",
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		if _, exists := repo.users["invalid_user"]; exists {
			t.Errorf("expected user with invalid account_type to not be created")
		}
	})
}


func TestApply_CustomFieldValidation(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	validHK := initconfig.InitHousekeeping{
		Interval:  "1h",
		DiskSpace: "10G",
		MaxAge:    "0",
	}

	t.Run("rejects database with invalid custom field type", func(t *testing.T) {
		repo := newMockRepo()
		cfg := initconfig.InitConfig{
			Databases: []initconfig.InitDatabase{
				{
					Name:         "InvalidTypeDB",
					Housekeeping: validHK,
					CustomFields: []initconfig.InitCustomField{
						{Name: "bad_field", Type: "NOT_A_TYPE"},
					},
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		if len(repo.databases) != 0 {
			t.Errorf("expected database with invalid custom field type to be skipped, got %+v", repo.databases)
		}
	})

	t.Run("rejects database with reserved or empty custom field name", func(t *testing.T) {
		for _, reservedName := range []string{"id", "status", "timestamp", "media_type", "ID", "  ", ""} {
			repo := newMockRepo()
			cfg := initconfig.InitConfig{
				Databases: []initconfig.InitDatabase{
					{
						Name:         "ReservedFieldDB",
						Housekeeping: validHK,
						CustomFields: []initconfig.InitCustomField{
							{Name: reservedName, Type: "TEXT"},
						},
					},
				},
			}

			if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
				t.Fatalf("Apply failed for %q: %v", reservedName, err)
			}

			if len(repo.databases) != 0 {
				t.Errorf("expected database with reserved/empty custom field name %q to be skipped, got %+v", reservedName, repo.databases)
			}
		}
	})
}

func TestApply_DistributedLockAndDatabaseExistsRecovery(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	validHK := initconfig.InitHousekeeping{
		Interval:  "1h",
		DiskSpace: "10G",
		MaxAge:    "0",
	}

	t.Run("acquires lock, retries while another pod holds it, reads DBs after lock, and releases lock", func(t *testing.T) {
		ctx := context.Background()
		repo := newMockRepo()

		var events []string
		var acquireAttempts int
		var acquiredLockName, acquiredOwner, releasedLockName, releasedOwner string
		var acquiredTTL time.Duration
		var releaseCtxErr error

		existingDBID := ulid.MustParse("01J1234567890123456789ABCD")

		repo.acquireLockFunc = func(ctx context.Context, lockName, ownerID string, ttl time.Duration) (bool, error) {
			acquireAttempts++
			events = append(events, "acquire")
			acquiredLockName = lockName
			acquiredOwner = ownerID
			acquiredTTL = ttl
			if acquireAttempts < 3 {
				return false, nil
			}
			// Simulate the other pod finishing database creation right before releasing the lock.
			repo.databases = []repository.Database{{ID: existingDBID, Name: "SharedDB"}}
			return true, nil
		}
		repo.getDatabasesFunc = func(ctx context.Context) ([]repository.Database, error) {
			events = append(events, "get_databases")
			return repo.databases, nil
		}
		repo.createDatabaseFunc = func(ctx context.Context, db repository.Database) (repository.Database, error) {
			events = append(events, "create_database")
			t.Fatalf("did not expect CreateDatabase for %q once visible after lock acquisition", db.Name)
			return repository.Database{}, nil
		}
		repo.releaseLockFunc = func(releaseCtx context.Context, lockName, ownerID string) (bool, error) {
			events = append(events, "release")
			releaseCtxErr = releaseCtx.Err()
			releasedLockName = lockName
			releasedOwner = ownerID
			return true, nil
		}

		cfg := initconfig.InitConfig{
			Databases: []initconfig.InitDatabase{
				{Name: "SharedDB", Housekeeping: validHK},
			},
			Users: []initconfig.InitUser{
				{
					Name:     "alice",
					Password: "SecretPassword123",
					Permissions: []initconfig.InitUserPermission{
						{DatabaseName: "SharedDB", CanView: true, CanCreate: true},
					},
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		if acquireAttempts != 3 {
			t.Errorf("expected 3 AcquireLock attempts (2 retries + 1 success), got %d", acquireAttempts)
		}
		if acquiredLockName != "init_config" || releasedLockName != "init_config" {
			t.Errorf("expected lock name 'init_config', got acquire=%q release=%q", acquiredLockName, releasedLockName)
		}
		if !strings.HasPrefix(acquiredOwner, "initconfig-") || acquiredOwner != releasedOwner {
			t.Errorf("expected matching 'initconfig-*' ownerID, got acquire=%q release=%q", acquiredOwner, releasedOwner)
		}
		if acquiredTTL != 2*time.Minute {
			t.Errorf("expected lock TTL 2m, got %v", acquiredTTL)
		}
		if releaseCtxErr != nil {
			t.Errorf("expected detached release context, got %v", releaseCtxErr)
		}
		if len(events) < 5 || events[0] != "acquire" || events[1] != "acquire" || events[2] != "acquire" || events[3] != "get_databases" || events[len(events)-1] != "release" {
			t.Errorf("unexpected operation order: %v", events)
		}
		if len(repo.permissions) != 1 || repo.permissions[0].DatabaseID != existingDBID {
			t.Fatalf("expected user permission bound to %q, got %+v", existingDBID, repo.permissions)
		}
	})

	t.Run("releases lock with non-canceled context even when Apply ctx is canceled mid-run", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		repo := newMockRepo()

		var releaseCalled bool
		var releaseCtxErr error

		repo.getDatabasesFunc = func(ctx context.Context) ([]repository.Database, error) {
			cancel()
			return nil, ctx.Err()
		}
		repo.releaseLockFunc = func(releaseCtx context.Context, lockName, ownerID string) (bool, error) {
			releaseCalled = true
			releaseCtxErr = releaseCtx.Err()
			return true, nil
		}

		cfg := initconfig.InitConfig{}
		err := initconfig.Apply(ctx, &cfg, repo, logger, "")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if !releaseCalled {
			t.Fatal("expected ReleaseLock to be called after mid-run cancellation")
		}
		if releaseCtxErr != nil {
			t.Fatalf("expected detached ReleaseLock ctx err == nil, got %v", releaseCtxErr)
		}
	})

	t.Run("returns error when ctx expires while waiting for lock", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()

		repo := newMockRepo()
		getDBsCalled := false
		repo.acquireLockFunc = func(ctx context.Context, lockName, ownerID string, ttl time.Duration) (bool, error) {
			return false, nil
		}
		repo.getDatabasesFunc = func(ctx context.Context) ([]repository.Database, error) {
			getDBsCalled = true
			return nil, nil
		}

		cfg := initconfig.InitConfig{}
		err := initconfig.Apply(ctx, &cfg, repo, logger, "")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded while waiting for lock, got %v", err)
		}
		if getDBsCalled {
			t.Errorf("expected GetDatabases not to run when lock was never acquired")
		}
	})

	t.Run("recovers from ErrDatabaseExists by refreshing database ID map for permissions", func(t *testing.T) {
		ctx := context.Background()
		repo := newMockRepo()

		racedDBID := ulid.MustParse("01J9999999999999999999ZZZZ")
		getCalls := 0

		repo.getDatabasesFunc = func(ctx context.Context) ([]repository.Database, error) {
			getCalls++
			if getCalls == 1 {
				return nil, nil
			}
			return []repository.Database{{ID: racedDBID, Name: "RacedDB"}}, nil
		}
		repo.createDatabaseFunc = func(ctx context.Context, db repository.Database) (repository.Database, error) {
			return repository.Database{}, customerrors.ErrDatabaseExists
		}

		cfg := initconfig.InitConfig{
			Databases: []initconfig.InitDatabase{
				{Name: "RacedDB", Housekeeping: validHK},
			},
			Users: []initconfig.InitUser{
				{
					Name:     "bob",
					Password: "SecretPassword123",
					Permissions: []initconfig.InitUserPermission{
						{DatabaseName: "RacedDB", CanView: true, CanEdit: true},
					},
				},
			},
		}

		if err := initconfig.Apply(ctx, &cfg, repo, logger, ""); err != nil {
			t.Fatalf("Apply failed: %v", err)
		}

		if getCalls != 2 {
			t.Errorf("expected 2 GetDatabases calls (initial + refresh after ErrDatabaseExists), got %d", getCalls)
		}
		if len(repo.permissions) != 1 {
			t.Fatalf("expected 1 permission assignment, got %d", len(repo.permissions))
		}
		if repo.permissions[0].DatabaseID != racedDBID {
			t.Errorf("expected permission DatabaseID %q, got %q", racedDBID, repo.permissions[0].DatabaseID)
		}
		if !repo.permissions[0].Roles.HasAccess(repository.AccessView) || !repo.permissions[0].Roles.HasAccess(repository.AccessEdit) {
			t.Errorf("expected AccessView and AccessEdit permissions set, got %v", repo.permissions[0].Roles)
		}
	})
}
