package fsutil

// systemPersonal: on macOS the folders are always called Desktop, Documents
// ... on disk (only the Finder shows translated names).
func systemPersonal(string) []string { return nil }
