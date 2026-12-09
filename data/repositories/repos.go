package repos

import (
	"embed"
)

//go:embed *.json *.yaml
var FS embed.FS
