package importer

import "context"

type SourceProvider interface {
	ID() string
	Capabilities() ProviderCapability
	Probe(ctx context.Context, creds Credentials) (ProbeResult, error)
	ListSources(ctx context.Context, creds Credentials) (SourceInfo, error)
	ListGuildContainers(ctx context.Context, creds Credentials, guildID string, includeThreads bool) (ContainerTree, error)
	FetchPage(ctx context.Context, creds Credentials, req PageRequest) (PageResult, error)
	ResolveAttachment(ctx context.Context, creds Credentials, msg NormalizedMessage, att NormalizedAttachment) (DownloadSource, error)
	RefreshCDNURLs(ctx context.Context, creds Credentials, urls []string) (map[string]string, error)
}

// ArchiveEvictor is optionally implemented by providers that cache parsed local archives in RAM.
type ArchiveEvictor interface {
	EvictArchive(archivePath string)
}
