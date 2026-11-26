package domain

// Workspaces (B015). A workspace is one folder with its own database and service. Its name is stored in its data,
// so a backup or an export carries it; the list of workspaces this Mac knows is kept by the desktop app, not here.

const MaxWorkspaceName = 80

type WorkspaceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type RenameWorkspace struct {
	OperationID string `json:"operationId"`
	Name        string `json:"name"`
}

// ValidWorkspaceName trims a name and checks it is 1–80 characters of ordinary text.
func ValidWorkspaceName(s string) (string, error) {
	return cleanLine("name", s, MaxWorkspaceName, true)
}
