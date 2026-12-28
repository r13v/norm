module github.com/r13v/norm

go 1.27.5

require (
	github.com/bmatcuk/doublestar/v4 v4.10.7
	github.com/goccy/go-yaml v1.19.2
	github.com/odvcencio/gotreesitter v0.59.0
	github.com/taigrr/goat v0.0.1
	github.com/tailscale/hujson v0.0.0-20261214173757-8cf2fc3ee7af
)

// The dependencies of the evals contain Go files.
ignore ./evals
