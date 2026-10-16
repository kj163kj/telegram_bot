package api

import "encoding/json"

const aiConfidenceSQL = `COALESCE(JSON_EXTRACT(details_json,'$.details.confidence'),JSON_EXTRACT(details_json,'$.confidence'))`
const aiTypeSQL = `COALESCE(JSON_EXTRACT(details_json,'$.details.type_key'),JSON_EXTRACT(details_json,'$.type_key'))`

func decodeLogDetails(raw string) map[string]any {
	fields := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &fields)
	if nested, ok := fields["details"].(map[string]any); ok {
		for key, value := range nested {
			fields[key] = value
		}
	}
	return fields
}
