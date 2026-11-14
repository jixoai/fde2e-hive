package cmd

// generatedOperation is one API operation's CLI projection. The data lives in
// operations_generated.go (rendered by `hive gen` from the server's x-hive-*
// OpenAPI extensions); the type is hand-written so the package compiles before
// the first generation.
type generatedOperation struct {
	Key         string
	OperationID string
	Command     string
	Audience    string
	Destructive bool
}
