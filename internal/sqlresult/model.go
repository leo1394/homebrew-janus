// Package sqlresult defines database results independent of the storage engine.
package sqlresult

type Cell struct {
    Type string `json:"type"`
    Value string `json:"value,omitempty"`
    Size int `json:"size,omitempty"`
}
type Result struct {
    Columns []string `json:"columns"`
    Rows [][]Cell `json:"rows"`
    Truncated bool `json:"truncated"`
    Changes int64 `json:"changes,omitempty"`
}
