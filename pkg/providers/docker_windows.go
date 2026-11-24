package providers

const (
	defaultDockerRunTemplate = `@echo off
docker run --rm -i -t -v %%cd%%:/tmp/cmd -w /tmp/cmd "%s:%s" %%*
`

	dockerWrapperSuffix = ".cmd"
)
