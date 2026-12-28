// Command laravel is the laravel Plugin: the Laravel
// Recipe, for a Project with an artisan file. Its answer comes from the
// Project's files: the database, Services and queue worker from .env (or
// .env.example before there is one), the Node package manager from the
// lockfile, the Test Database from .env.testing and phpunit.xml, and the
// s3 disk from whether the Project's config declares RustFS.
package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/getbarn/plugins/sdk"
)

func main() {
	sdk.Run(sdk.Plugin{Recipes: map[string]sdk.Recipe{"laravel": recipe}})
}

// webCommand serves the app with PHP's built-in server and 8 workers, which
// spike #4 found matches PHP-FPM once Barn serves public/ itself (see
// static_dir). Laravel ignores PHP_CLI_SERVER_WORKERS without --no-reload, so
// artisan doesn't restart itself when .env changes: Barn restarts the
// Worktree's Processes when it changes .env. --no-reload is also what lets
// PHP_INI_SCAN_DIR reach the server, adding Barn's PHP ini
// ({php_ini_dir}: no OPcache revalidation delay, so an edited Blade view
// shows on the next request, spike #2; and $_SERVER['HTTPS'] set, so the app
// builds https:// URLs behind Barn's proxy without trusting it).
const webCommand = "PHP_INI_SCAN_DIR=$PHP_INI_SCAN_DIR:{php_ini_dir} PHP_CLI_SERVER_WORKERS=8 php artisan serve --host=127.0.0.1 --port={port} --no-reload"

func recipe(p sdk.Project) (sdk.RecipeResult, error) {
	env := laravelEnv{p.EnvFile()}
	l := sdk.Layer{Processes: map[string]sdk.Process{}}
	l.Processes["web"] = sdk.Process{Command: webCommand, Primary: true, StaticDir: "public"}
	if env.setting("QUEUE_CONNECTION", "database") != "sync" {
		l.Processes["queue"] = sdk.Process{Command: "php artisan queue:work"}
	}
	l.Env = map[string]string{"APP_URL": "{url}"}
	l.Services = map[string]string{}
	res := sdk.RecipeResult{TestEnv: &sdk.TestEnv{File: testEnvFile}}
	res.Warnings = database(&l, p, env)
	services(&l, env)
	res.Warnings = append(res.Warnings, objectStorage(&l, p)...)
	l.Worktree = &sdk.Worktree{OnCreate: setup(p)}
	// Every Worktree but the main one gets its own Redis keys and cache
	// entries, so its queue worker never runs another Worktree's jobs. The
	// main Worktree keeps Laravel's defaults (derived from APP_NAME).
	l.LinkedEnv = map[string]string{
		"REDIS_PREFIX": "{project}_{worktree}_",
		"CACHE_PREFIX": "{project}_{worktree}_",
	}
	res.Layer = l
	res.TestDatabase = autoTestDatabase(p)
	res.TestDatabaseWarnings = testDatabaseWarnings(p)
	return res, nil
}

// keyGenerate gives a .env without an APP_KEY one. A fresh clone's .env is a
// copy of .env.example, whose APP_KEY is empty; another Worktree's .env is a
// copy of the main Worktree's, so it shares its key and keeps it.
const keyGenerate = `grep -Eq "^APP_KEY=[\"']?[^\"'[:space:]#]" .env || php artisan key:generate`

// setup are the setup steps: Composer packages, an app key if .env has none
// (Composer's autoloader first: artisan needs it), Node packages with the
// package manager whose lockfile the Project has, and the public/storage
// link. When package.json has no vendor/ dependencies or install lifecycle
// hooks, Composer and Node packages install in parallel to cut setup time.
func setup(p sdk.Project) []string {
	if !p.Exists("package.json") {
		return []string{"composer install", keyGenerate, "php artisan storage:link"}
	}
	manager := "npm"
	for _, lock := range []struct{ file, manager string }{
		{"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"package-lock.json", "npm"},
	} {
		if p.Exists(lock.file) {
			manager = lock.manager
			break
		}
	}
	if nodeDependsOnComposer(p) {
		return []string{"composer install", keyGenerate, manager + " install", "php artisan storage:link"}
	}
	install := fmt.Sprintf(`composer install & c=$!; %s install & n=$!; s=0; wait "$c" || s=$?; wait "$n" || s=$?; exit "$s"`, manager)
	return []string{install, keyGenerate, "php artisan storage:link"}
}

// nodeDependsOnComposer reports whether installing Node packages may depend
// on Composer packages or APP_KEY being ready first: e.g. pnpm workspaces
// (pnpm-workspace.yaml), package.json referencing file:vendor/... (such as
// Ziggy), declaring workspaces (whose sub-packages may define their own
// lifecycle hooks), or declaring install lifecycle hooks (preinstall,
// install, postinstall, prepublish, preprepare, prepare, postprepare,
// dependencies, pnpm:devPreinstall) that may invoke artisan.
func nodeDependsOnComposer(p sdk.Project) bool {
	if p.Exists("pnpm-workspace.yaml") || p.Exists("pnpm-workspace.yml") {
		return true
	}
	data, err := p.ReadFile("package.json")
	if err != nil {
		return true
	}
	var pkg struct {
		Dependencies         map[string]string `json:"dependencies"`
		DevDependencies      map[string]string `json:"devDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
		Overrides            map[string]any    `json:"overrides"`
		Resolutions          map[string]string `json:"resolutions"`
		Pnpm                 struct {
			Overrides           any               `json:"overrides"`
			PatchedDependencies map[string]string `json:"patchedDependencies"`
		} `json:"pnpm"`
		Scripts    map[string]string `json:"scripts"`
		Workspaces json.RawMessage   `json:"workspaces"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return true
	}
	if ws := strings.TrimSpace(string(pkg.Workspaces)); ws != "" && ws != "null" && ws != "[]" && ws != "{}" {
		return true
	}
	for _, deps := range []map[string]string{
		pkg.Dependencies, pkg.DevDependencies, pkg.OptionalDependencies, pkg.PeerDependencies,
		pkg.Resolutions, pkg.Pnpm.PatchedDependencies,
	} {
		for _, spec := range deps {
			if strings.Contains(spec, "vendor/") || strings.HasSuffix(spec, "vendor") {
				return true
			}
		}
	}
	if anyVendorRef(pkg.Overrides) || anyVendorRef(pkg.Pnpm.Overrides) {
		return true
	}
	for _, hook := range []string{
		"preinstall", "install", "postinstall",
		"prepublish", "preprepare", "prepare", "postprepare",
		"dependencies", "pnpm:devPreinstall",
	} {
		if strings.TrimSpace(pkg.Scripts[hook]) != "" {
			return true
		}
	}
	return false
}

// anyVendorRef recursively inspects JSON override structures (including nested
// npm package overrides such as {"pkg": {"ziggy-js": "file:vendor/..."}}) for
// references to Composer's vendor directory.
func anyVendorRef(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, "vendor/") || strings.HasSuffix(x, "vendor")
	case map[string]any:
		for _, child := range x {
			if anyVendorRef(child) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if anyVendorRef(child) {
				return true
			}
		}
	}
	return false
}

// services adds Redis when the cache, queue or session use it, and Mailpit,
// which catches the Project's mail, always, each at its Engine's default
// version.
func services(l *sdk.Layer, env laravelEnv) {
	redis := env.setting("CACHE_STORE", env.setting("CACHE_DRIVER", "database")) == "redis" ||
		env.setting("QUEUE_CONNECTION", "database") == "redis" ||
		env.setting("SESSION_DRIVER", "database") == "redis"
	if redis {
		l.Services["redis"] = ""
		l.Env["REDIS_HOST"] = "{redis_host}"
		l.Env["REDIS_PORT"] = "{redis_port}"
		l.Env["REDIS_PASSWORD"] = "{redis_password}"
	}
	l.Services["mailpit"] = ""
	l.Env["MAIL_MAILER"] = "smtp"
	l.Env["MAIL_HOST"] = "{mailpit_host}"
	l.Env["MAIL_PORT"] = "{mailpit_port}"
}

// objectStorage points Laravel's stock s3 disk at the Worktree's Bucket in
// RustFS when the Project declares RustFS: it's opt-in, so a Project that
// doesn't keeps its AWS_ settings, such as real AWS ones. It leaves
// FILESYSTEM_DISK alone, so whether the app uses the s3 disk stays the
// Project's choice, and Buckets the Project declares in barn.toml, which
// it wires into its own env. It returns a warning when composer.json lacks
// the package the s3 disk needs.
func objectStorage(l *sdk.Layer, p sdk.Project) []string {
	if _, ok := p.Services()["rustfs"]; !ok {
		return nil
	}
	l.Env["AWS_ACCESS_KEY_ID"] = "{rustfs_username}"
	l.Env["AWS_SECRET_ACCESS_KEY"] = "{rustfs_password}"
	l.Env["AWS_DEFAULT_REGION"] = "us-east-1"
	l.Env["AWS_BUCKET"] = "{rustfs_bucket}"
	l.Env["AWS_ENDPOINT"] = "{rustfs_endpoint}"
	l.Env["AWS_URL"] = "{rustfs_endpoint}/{rustfs_bucket}"
	l.Env["AWS_USE_PATH_STYLE_ENDPOINT"] = "true"
	if p.ComposerPackages()[s3Package] {
		return nil
	}
	return []string{fmt.Sprintf("composer.json doesn't require %s, which Laravel's s3 disk needs to use "+
		"the rustfs Service the Project declares, so Storage::disk('s3') fails; "+
		"add it with `composer require %s \"^3.0\"`", s3Package, s3Package)}
}

// s3Package is the Flysystem adapter Laravel's s3 disk needs.
const s3Package = "league/flysystem-aws-s3-v3"

// connections maps the Laravel DB_CONNECTION values Barn has a database
// engine for to that engine, and whether it is a file in each Worktree
// (SQLite) rather than a database in a Service.
var connections = map[string]struct {
	engine string
	file   bool
}{
	"sqlite":  {"sqlite", true},
	"pgsql":   {"postgres", false},
	"mysql":   {"mysql", false},
	"mariadb": {"mariadb", false},
}

// database gives the Project the database its DB_CONNECTION names: a
// database in a database Service (Postgres, MySQL, MariaDB), or a SQLite
// file per Worktree. It returns a warning for a connection Barn has no
// database for.
func database(l *sdk.Layer, p sdk.Project, env laravelEnv) []string {
	connection := env.setting("DB_CONNECTION", "sqlite")
	c, ok := connections[connection]
	if !ok {
		known := slices.Sorted(maps.Keys(connections))
		return []string{fmt.Sprintf("DB_CONNECTION is %q, which Barn has no database for "+
			"(it knows %s and %s), so the Project's DB_ settings are left alone; "+
			"set [database] in barn.toml to use one of Barn's", connection,
			strings.Join(known[:len(known)-1], ", "), known[len(known)-1])}
	}
	l.Env["DB_CONNECTION"] = connection
	l.Env["DB_DATABASE"] = "{db}"
	if c.file {
		l.Database = &sdk.Database{Engine: c.engine, Path: sqlitePath(p, env)}
		return nil
	}
	l.Database = &sdk.Database{Engine: c.engine}
	l.Env["DB_HOST"] = "{db_host}"
	l.Env["DB_PORT"] = "{db_port}"
	l.Env["DB_USERNAME"] = "{db_username}"
	l.Env["DB_PASSWORD"] = "{db_password}"
	return nil
}

// sqlitePath is the SQLite file relative to the Worktree: Laravel's default,
// database/database.sqlite, unless DB_DATABASE is a file inside the Worktree.
// (After the Env Patch, DB_DATABASE is the Worktree's own file, by its
// absolute path.)
func sqlitePath(p sdk.Project, env laravelEnv) string {
	file := env.setting("DB_DATABASE", "")
	if rel, ok := p.Rel(file); ok && path.IsAbs(file) {
		return rel
	}
	return "database/database.sqlite"
}

// laravelEnv is the settings the Recipe reads from the Project's env file.
type laravelEnv struct{ env sdk.EnvFile }

// setting is the value of key the way Laravel's env() reads it, or def,
// Laravel's own default in its config files, if it's unset or null.
func (e laravelEnv) setting(key, def string) string {
	v, ok := e.env.Get(key)
	if v = strings.TrimSpace(v); !ok || v == "" || strings.EqualFold(v, "null") || strings.EqualFold(v, "(null)") {
		return def
	}
	return v
}
