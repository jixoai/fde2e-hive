package output

import "gopkg.in/yaml.v3"

func yamlMarshal(value any) ([]byte, error) {
	return yaml.Marshal(value)
}
