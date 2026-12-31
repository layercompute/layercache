// Package nativestores describes local stores whose contents and retention
// remain under the control of the native client.
package nativestores

const Directory = "native-stores"

type Store struct {
	Name string
	// Variables are assigned only as fallbacks. Read existing variables
	// (including alternate spellings) before the local default.
	Variables []string
	Overrides []string
}

var Stores = []Store{
	{"pnpm", []string{"npm_config_store_dir", "pnpm_config_store_dir"}, []string{"NPM_CONFIG_STORE_DIR", "PNPM_CONFIG_STORE_DIR", "XCR_PNPM_STORE_DIR"}},
	{"npm", []string{"npm_config_cache"}, []string{"NPM_CONFIG_CACHE"}},
	{"yarn", []string{"YARN_CACHE_FOLDER"}, nil},
	{"pip", []string{"PIP_CACHE_DIR"}, nil},
	{"uv", []string{"UV_CACHE_DIR"}, nil},
	{"go-build", []string{"GOCACHE"}, nil},
	{"cocoapods", []string{"CP_CACHE_DIR"}, nil},
}
