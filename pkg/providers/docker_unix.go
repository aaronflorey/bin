//go:build !windows

package providers

const (
	defaultDockerRunTemplate = `#!/bin/sh
	termflag=$([ -t 0 ] && echo -n "-t")
	docker run --rm -i $termflag -v ${PWD}:/tmp/cmd -w /tmp/cmd '%s:%s' "$@"`

	dockerWrapperSuffix = ""
)
