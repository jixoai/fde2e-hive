package spec

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// CLIException is one non-CLI operation and the reason it is exempt.
type CLIException struct {
	Method      string
	Path        string
	OperationID string
	Reason      string
}

// CLIReport is the result of the CLI parity lint.
type CLIReport struct {
	Operations int
	Browser    []CLIException
	Client     []CLIException
}

type cliLintDocument struct {
	Paths map[string]map[string]struct {
		OperationID string `json:"operationId"`
		Audience    string `json:"x-hive-audience"`
		Name        string `json:"x-hive-name"`
		Reason      string `json:"x-hive-reason"`
	} `json:"paths"`
}

// LintCLI validates the committed OpenAPI document's CLI projection.
//
// It fails when an operation is missing audience metadata, when a user/admin
// operation has no command name, or when a browser-only exception lacks a
// reviewable reason. It also prints every browser exception so reviewers can
// see the full UI-only surface at a glance.
func LintCLI(path string) (*CLIReport, error) {
	if path == "" {
		path = DefaultPath
	}
	if err := Check(path); err != nil {
		return nil, err
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc cliLintDocument
	if err := json.Unmarshal(payload, &doc); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	report := &CLIReport{}
	var problems []string
	for path, item := range doc.Paths {
		for method, op := range item {
			if op.OperationID == "" {
				continue
			}
			report.Operations++
			switch op.Audience {
			case "user", "admin":
				if strings.TrimSpace(op.Name) == "" {
					problems = append(problems, fmt.Sprintf("%s %s (%s): CLI-visible operation needs x-hive-name; default is to expose the CLI", strings.ToUpper(method), path, op.OperationID))
				}
			case "public":
				// Public operations may legitimately be unnamed (health probes).
			case "browser", "client":
				if problem := httpapi.ValidateCLIReason(op.Reason); problem != "" {
					problems = append(problems, fmt.Sprintf("%s %s (%s): %s; add `// hive-cli:ignore: <reason>`", strings.ToUpper(method), path, op.OperationID, problem))
					continue
				}
				exception := CLIException{
					Method: strings.ToUpper(method), Path: path, OperationID: op.OperationID, Reason: op.Reason,
				}
				if op.Audience == "client" {
					report.Client = append(report.Client, exception)
				} else {
					report.Browser = append(report.Browser, exception)
				}
			default:
				problems = append(problems, fmt.Sprintf("%s %s (%s): invalid x-hive-audience %q", strings.ToUpper(method), path, op.OperationID, op.Audience))
			}
		}
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		return report, fmt.Errorf("CLI parity lint failed:\n  %s", strings.Join(problems, "\n  "))
	}
	sort.Slice(report.Browser, func(i, j int) bool {
		if report.Browser[i].Path == report.Browser[j].Path {
			return report.Browser[i].Method < report.Browser[j].Method
		}
		return report.Browser[i].Path < report.Browser[j].Path
	})
	sort.Slice(report.Client, func(i, j int) bool {
		if report.Client[i].Path == report.Client[j].Path {
			return report.Client[i].Method < report.Client[j].Method
		}
		return report.Client[i].Path < report.Client[j].Path
	})
	return report, nil
}
