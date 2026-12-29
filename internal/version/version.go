// Package version defines the application identity once, shared by the
// crawler User-Agent (internal/config) and the generated website's meta
// generator tag (internal/sitegen). The go.mod module path carries no
// application version and local builds report "(devel)" in their build
// info, so these constants are the single source of truth: bump Version
// when cutting a release and keep Module in sync with go.mod.
package version

// Module is the go.mod module path, used for the project URL.
const Module = "github.com/exiguus/fedimatch"

// Name is the application name, the last element of Module.
const Name = "fedimatch"

// Version is the application version.
const Version = "0.2"

// UserAgent is the default crawler identification string, the fallback for
// CRAWL_USER_AGENT.
const UserAgent = Name + "/" + Version + " (+https://" + Module + ")"

// Generator is the content of the generated website's meta generator tag.
const Generator = Name + "/" + Version
