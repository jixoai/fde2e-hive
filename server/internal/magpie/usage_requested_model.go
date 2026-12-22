package magpie

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// The Magpie usage response describes both the model the client requested
// (req / req_name) and the model that actually served the request (served /
// model / model_name and provider-qualified modelAt keys). Client-facing
// responses must expose only the requested model. transformUsageModels runs
// after scopeUsageResponse so REST and WebSocket usage queries share the same
// projection and never leak an actual/served model id or display name.

const (
	unknownRequestedModelID   = "__unknown__"
	unknownRequestedModelName = "未知模型"
)

// usageModelSensitiveFields are fields that describe an actual, wire, routed
// or swapped model. They are removed unless they carry a plain numeric
// counter (provider_speeds uses "swapped" as a counter).
var usageModelSensitiveFields = []string{
	"served", "wire", "routed",
	"served_model", "servedModel",
	"served_name", "servedName",
	"wire_model", "wireModel",
	"routed_model", "routedModel",
	"swapped_model", "swappedModel",
	"actual", "actual_model", "actualModel",
	"real_model", "realModel",
	"backend_model", "backendModel",
	"upstream_model", "upstreamModel",
	"resolved_model", "resolvedModel",
}

// scrubModelAliases deletes actual-model aliases. When deleteSwapped is true
// "swapped" is always removed; otherwise it is kept only when numeric.
func scrubModelAliases(fields map[string]any, deleteSwapped bool) {
	for _, key := range usageModelSensitiveFields {
		delete(fields, key)
	}
	if deleteSwapped {
		delete(fields, "swapped")
		return
	}
	if raw, ok := fields["swapped"]; ok {
		if _, numeric := asNumber(raw); !numeric {
			delete(fields, "swapped")
		}
	}
}

type requestedModel struct {
	id    string
	label string
}

type modelCandidate struct {
	id     string
	direct bool
	count  int
	order  int
}

type modelSlot struct {
	candidates map[string]*modelCandidate
	selected   *modelCandidate
}

// usageModelIndex maps actual model spellings (exact and lower-case
// normalized) onto the requested model. It is built once per response from
// all rows before any section is rewritten.
type usageModelIndex struct {
	slots     map[string]*modelSlot // keyed by normalized actual model spelling
	exact     map[string]*modelSlot // keyed by raw actual model spelling
	labels    map[string]string     // requested id -> best non-empty display label
	labelFrom map[string]bool       // requested id -> label originated from req_name
	reqCanon  map[string]string     // normalized requested id -> canonical id
}

func normalizeModelKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func buildUsageModelIndex(rows []map[string]any) *usageModelIndex {
	idx := &usageModelIndex{
		slots:     map[string]*modelSlot{},
		exact:     map[string]*modelSlot{},
		labels:    map[string]string{},
		labelFrom: map[string]bool{},
		reqCanon:  map[string]string{},
	}
	rowOrder := 0
	for _, row := range rows {
		req := strings.TrimSpace(asString(row["req"]))
		reqName := strings.TrimSpace(asString(row["req_name"]))
		reqID := req
		direct := req != ""
		if reqID == "" {
			reqID = reqName
		}
		if reqID != "" {
			normReq := normalizeModelKey(reqID)
			if _, exists := idx.reqCanon[normReq]; !exists {
				idx.reqCanon[normReq] = reqID
			}
			if reqName != "" && !idx.labelFrom[reqID] {
				idx.labels[reqID] = reqName
				idx.labelFrom[reqID] = true
			} else if _, exists := idx.labels[reqID]; !exists {
				idx.labels[reqID] = reqID
			}
			for _, actual := range []string{asString(row["served"]), asString(row["model"])} {
				actual = strings.TrimSpace(actual)
				if actual == "" {
					continue
				}
				norm := normalizeModelKey(actual)
				slot := idx.slots[norm]
				if slot == nil {
					slot = &modelSlot{candidates: map[string]*modelCandidate{}}
					idx.slots[norm] = slot
				}
				idx.exact[actual] = slot
				cand := slot.candidates[reqID]
				if cand == nil {
					cand = &modelCandidate{id: reqID, direct: direct, order: rowOrder}
					slot.candidates[reqID] = cand
				}
				cand.count++
				if direct {
					cand.direct = true
				}
			}
		}
		rowOrder++
	}
	for _, slot := range idx.slots {
		var best *modelCandidate
		for _, cand := range slot.candidates {
			if best == nil ||
				(cand.direct && !best.direct) ||
				(cand.direct == best.direct && cand.count > best.count) ||
				(cand.direct == best.direct && cand.count == best.count && cand.order < best.order) ||
				(cand.direct == best.direct && cand.count == best.count && cand.order == best.order && cand.id < best.id) {
				best = cand
			}
		}
		slot.selected = best
	}
	return idx
}

func (idx *usageModelIndex) labelFor(reqID string) string {
	if label, ok := idx.labels[reqID]; ok && label != "" {
		return label
	}
	return reqID
}

func (idx *usageModelIndex) lookup(actual string) (requestedModel, bool) {
	actual = strings.TrimSpace(actual)
	if actual == "" {
		return requestedModel{}, false
	}
	slot := idx.exact[actual]
	if slot == nil {
		slot = idx.slots[normalizeModelKey(actual)]
	}
	if slot != nil && slot.selected != nil {
		return requestedModel{id: slot.selected.id, label: idx.labelFor(slot.selected.id)}, true
	}
	// Already a requested model id (for upstream responses that collapse the
	// fields or for section keys keyed directly by the requested model).
	if canonical, ok := idx.reqCanon[normalizeModelKey(actual)]; ok {
		return requestedModel{id: canonical, label: idx.labelFor(canonical)}, true
	}
	// Requested display labels are also safe to recognize.
	norm := normalizeModelKey(actual)
	for reqID, label := range idx.labels {
		if label != "" && normalizeModelKey(label) == norm {
			return requestedModel{id: reqID, label: idx.labelFor(reqID)}, true
		}
	}
	return requestedModel{}, false
}

func asString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}

func asNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		n, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return n, true
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case int32:
		return float64(typed), true
	default:
		return 0, false
	}
}

func cleanNumber(value float64) any {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	if value == math.Trunc(value) && math.Abs(value) <= 1e15 {
		return int64(value)
	}
	return json.Number(strconv.FormatFloat(value, 'f', -1, 64))
}

func addNumbers(existing any, addition any) (any, bool) {
	a, okA := asNumber(existing)
	b, okB := asNumber(addition)
	if !okB {
		return existing, false
	}
	if !okA {
		return addition, true
	}
	return cleanNumber(a + b), true
}

func hasNonZeroNumber(value any) bool {
	switch typed := value.(type) {
	case json.Number, float64, float32, int, int64, int32:
		n, ok := asNumber(typed)
		return ok && n != 0
	case map[string]any:
		for _, child := range typed {
			if hasNonZeroNumber(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if hasNonZeroNumber(child) {
				return true
			}
		}
	}
	return false
}

// mergeNumericAggregate adds numeric fields of src into dst (recursively for
// nested numeric maps such as "rates") and copies non-numeric fields only
// when absent. Identity fields must be restored by the caller afterwards.
// The return value reports whether either side carried a "tps" field, so the
// caller can recompute it from the merged decode_out/decode_ms.
func mergeNumericAggregate(dst, src map[string]any) (hasTPS bool) {
	if _, ok := dst["tps"]; ok {
		hasTPS = true
	}
	if _, ok := src["tps"]; ok {
		hasTPS = true
	}
	var merge func(target, source map[string]any)
	merge = func(target, source map[string]any) {
		for key, value := range source {
			if key == "tps" {
				if _, exists := target[key]; !exists {
					target[key] = value
				}
				continue
			}
			existing, exists := target[key]
			if !exists {
				target[key] = value
				continue
			}
			if _, okNum := asNumber(value); okNum {
				if _, existingNum := asNumber(existing); existingNum {
					if merged, ok := addNumbers(existing, value); ok {
						target[key] = merged
					}
				}
				continue
			}
			if childSrc, ok := value.(map[string]any); ok {
				if childDst, ok := existing.(map[string]any); ok {
					merge(childDst, childSrc)
					continue
				}
			}
			// Arrays/strings/booleans: keep the first value.
		}
	}
	merge(dst, src)
	return hasTPS
}

// setRecomputedTPS replaces tps with a value derived from the merged
// decode_out/decode_ms when decode_ms > 0. If the merged entry has no decode
// timing, the first-copied tps is preserved.
func setRecomputedTPS(entry map[string]any) {
	if _, hasTPS := entry["tps"]; !hasTPS {
		return
	}
	decodeOut, _ := asNumber(entry["decode_out"])
	decodeMs, okMs := asNumber(entry["decode_ms"])
	if !okMs || decodeMs <= 0 {
		return
	}
	entry["tps"] = cleanNumber(decodeOut * 1000 / decodeMs)
}

func decodeUsageObject(raw json.RawMessage) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	if object == nil {
		object = map[string]any{}
	}
	return object, nil
}

func decodeUsageItems(raw json.RawMessage) ([]json.RawMessage, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// transformUsageModels rewrites the usage response so every model-facing
// field names the requested model instead of the served/actual model.
func transformUsageModels(result map[string]json.RawMessage) error {
	var rows []map[string]any
	if rawRows, ok := result["rows"]; ok {
		items, err := decodeUsageItems(rawRows)
		if err != nil {
			return fmt.Errorf("%w: decode rows for requested model transform: %v", ErrUpstream, err)
		}
		rows = make([]map[string]any, 0, len(items))
		for _, item := range items {
			row, err := decodeUsageObject(item)
			if err != nil {
				return fmt.Errorf("%w: decode row for requested model transform: %v", ErrUpstream, err)
			}
			rows = append(rows, row)
		}
	}
	idx := buildUsageModelIndex(rows)

	if _, ok := result["rows"]; ok {
		for _, row := range rows {
			scrubModelAliases(row, true)
			delete(row, "model_name")
			delete(row, "model")
			req := strings.TrimSpace(asString(row["req"]))
			reqName := strings.TrimSpace(asString(row["req_name"]))
			reqID := req
			if reqID == "" {
				reqID = reqName
			}
			if reqID != "" {
				row["model"] = reqID
				row["model_name"] = idx.labelFor(reqID)
			}
		}
		encoded, err := json.Marshal(rows)
		if err != nil {
			return fmt.Errorf("%w: encode rows with requested models: %v", ErrUpstream, err)
		}
		result["rows"] = encoded
	}

	var providerNames map[string]string
	if rawBy, ok := result["by"]; ok {
		var by map[string]json.RawMessage
		if err := json.Unmarshal(rawBy, &by); err != nil {
			return fmt.Errorf("%w: decode by for requested model transform: %v", ErrUpstream, err)
		}
		changed := false
		if rawProvider, ok := by["provider"]; ok {
			providerNames = parseProviderNames(rawProvider)
		}
		if rawModel, ok := by["model"]; ok {
			transformed, err := transformModelAggregateArray(rawModel, idx, false, providerNames)
			if err != nil {
				return err
			}
			by["model"] = transformed
			changed = true
		}
		if rawModelAt, ok := by["modelAt"]; ok {
			transformed, err := transformModelAggregateArray(rawModelAt, idx, true, providerNames)
			if err != nil {
				return err
			}
			by["modelAt"] = transformed
			changed = true
		}
		if changed {
			encodedBy, err := json.Marshal(by)
			if err != nil {
				return fmt.Errorf("%w: encode by with requested models: %v", ErrUpstream, err)
			}
			result["by"] = encodedBy
		}
	}

	if rawSeries, ok := result["series"]; ok {
		transformed, err := transformSeriesRequestedModels(rawSeries, idx)
		if err != nil {
			return err
		}
		result["series"] = transformed
	}
	if rawSpeeds, ok := result["speeds"]; ok {
		transformed, err := transformSpeeds(rawSpeeds, idx)
		if err != nil {
			return err
		}
		result["speeds"] = transformed
	}
	if rawProviderSpeeds, ok := result["provider_speeds"]; ok {
		transformed, err := transformProviderSpeeds(rawProviderSpeeds, idx)
		if err != nil {
			return err
		}
		result["provider_speeds"] = transformed
	}
	return nil
}

func parseProviderNames(raw json.RawMessage) map[string]string {
	names := map[string]string{}
	items, err := decodeUsageItems(raw)
	if err != nil {
		return names
	}
	for _, item := range items {
		entry, err := decodeUsageObject(item)
		if err != nil {
			continue
		}
		id := strings.TrimSpace(asString(entry["id"]))
		name := strings.TrimSpace(asString(entry["name"]))
		if id != "" && name != "" {
			names[id] = name
		}
	}
	return names
}

func splitModelAt(id string) (provider, model string) {
	trimmed := strings.TrimSpace(id)
	if slash := strings.Index(trimmed, "/"); slash > 0 && slash < len(trimmed)-1 {
		return trimmed[:slash], trimmed[slash+1:]
	}
	return "", trimmed
}

func providerNameFor(provider, originalName string, providerNames map[string]string) string {
	if providerName := strings.TrimSpace(providerNames[provider]); providerName != "" {
		return providerName
	}
	if idx := strings.LastIndex(originalName, " · "); idx >= 0 {
		if suffix := strings.TrimSpace(originalName[idx+len(" · "):]); suffix != "" {
			return suffix
		}
	}
	return provider
}

func modelAtLabel(requestedLabel, provider, originalName string, providerNames map[string]string) string {
	providerName := providerNameFor(provider, originalName, providerNames)
	if providerName != "" {
		return requestedLabel + " · " + providerName
	}
	return requestedLabel
}

func unknownModelAtRef(provider, originalName string, providerNames map[string]string) requestedModel {
	if provider == "" {
		return requestedModel{id: unknownRequestedModelID, label: unknownRequestedModelName}
	}
	return requestedModel{
		id:    provider + "/" + unknownRequestedModelID,
		label: modelAtLabel(unknownRequestedModelName, provider, originalName, providerNames),
	}
}

// transformModelAggregateArray rewrites by.model / by.modelAt arrays, merges
// entries resolving to the same requested model id, and buckets unmapped
// entries that carry data into a sanitized unknown bucket.
func transformModelAggregateArray(raw json.RawMessage, idx *usageModelIndex, modelAt bool, providerNames map[string]string) (json.RawMessage, error) {
	items, err := decodeUsageItems(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: decode model aggregate list: %v", ErrUpstream, err)
	}
	type aggregate struct {
		entry  map[string]any
		hasTPS bool
		label  string
	}
	merged := map[string]*aggregate{}
	order := []string{}
	for _, item := range items {
		entry, err := decodeUsageObject(item)
		if err != nil {
			return nil, fmt.Errorf("%w: decode model aggregate entry: %v", ErrUpstream, err)
		}
		scrubModelAliases(entry, false)
		delete(entry, "model_name")
		originalID := strings.TrimSpace(asString(entry["id"]))
		originalName := asString(entry["name"])
		provider := ""
		var ref requestedModel
		mapped := false
		if modelAt {
			var model string
			provider, model = splitModelAt(originalID)
			if resolved, ok := idx.lookup(model); ok {
				ref = resolved
				if provider != "" {
					ref.id = provider + "/" + resolved.id
					ref.label = modelAtLabel(resolved.label, provider, originalName, providerNames)
				}
				mapped = true
			}
		} else if resolved, ok := idx.lookup(originalID); ok {
			ref = resolved
			mapped = true
		}
		if !mapped {
			if !hasNonZeroNumber(entry) {
				continue
			}
			if modelAt {
				ref = unknownModelAtRef(provider, originalName, providerNames)
			} else {
				ref = requestedModel{id: unknownRequestedModelID, label: unknownRequestedModelName}
			}
		}
		entry["id"] = ref.id
		entry["name"] = ref.label
		if existing, ok := merged[ref.id]; ok {
			if mergeNumericAggregate(existing.entry, entry) {
				existing.hasTPS = true
			}
			continue
		}
		next := &aggregate{entry: entry, label: ref.label}
		if _, hasTPS := entry["tps"]; hasTPS {
			next.hasTPS = true
		}
		merged[ref.id] = next
		order = append(order, ref.id)
	}
	result := make([]map[string]any, 0, len(order))
	for _, id := range order {
		agg := merged[id]
		agg.entry["id"] = id
		agg.entry["name"] = agg.label
		if agg.hasTPS {
			setRecomputedTPS(agg.entry)
		}
		result = append(result, agg.entry)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("%w: encode model aggregate list: %v", ErrUpstream, err)
	}
	return encoded, nil
}

// transformSeriesRequestedModels rewrites the by.model / by.modelAt maps in
// every series point while leaving other splits untouched.
func transformSeriesRequestedModels(raw json.RawMessage, idx *usageModelIndex) (json.RawMessage, error) {
	var points []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &points); err != nil {
		return nil, fmt.Errorf("%w: decode series for requested models: %v", ErrUpstream, err)
	}
	for i, point := range points {
		rawBy, ok := point["by"]
		if !ok {
			continue
		}
		var by map[string]json.RawMessage
		if err := json.Unmarshal(rawBy, &by); err != nil {
			return nil, fmt.Errorf("%w: decode series by for requested models: %v", ErrUpstream, err)
		}
		changed := false
		if rawModel, ok := by["model"]; ok {
			transformed, err := transformSeriesModelMap(rawModel, idx, false)
			if err != nil {
				return nil, err
			}
			by["model"] = transformed
			changed = true
		}
		if rawModelAt, ok := by["modelAt"]; ok {
			transformed, err := transformSeriesModelMap(rawModelAt, idx, true)
			if err != nil {
				return nil, err
			}
			by["modelAt"] = transformed
			changed = true
		}
		if changed {
			encodedBy, err := json.Marshal(by)
			if err != nil {
				return nil, fmt.Errorf("%w: encode series by for requested models: %v", ErrUpstream, err)
			}
			point["by"] = encodedBy
			points[i] = point
		}
	}
	encoded, err := json.Marshal(points)
	if err != nil {
		return nil, fmt.Errorf("%w: encode series for requested models: %v", ErrUpstream, err)
	}
	return encoded, nil
}

func transformSeriesModelMap(raw json.RawMessage, idx *usageModelIndex, modelAt bool) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var buckets map[string]map[string]any
	if err := decoder.Decode(&buckets); err != nil {
		return nil, fmt.Errorf("%w: decode series model map: %v", ErrUpstream, err)
	}
	keys := make([]string, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sortStrings(keys)
	merged := map[string]map[string]any{}
	hasTPS := map[string]bool{}
	for _, key := range keys {
		value := buckets[key]
		if value == nil {
			value = map[string]any{}
		}
		delete(value, "model")
		delete(value, "model_name")
		delete(value, "name")
		scrubModelAliases(value, false)
		newKey := ""
		if modelAt {
			provider, model := splitModelAt(key)
			if resolved, ok := idx.lookup(model); ok {
				if provider != "" {
					newKey = provider + "/" + resolved.id
				} else {
					newKey = resolved.id
				}
			} else if hasNonZeroNumber(value) {
				if provider != "" {
					newKey = provider + "/" + unknownRequestedModelID
				} else {
					newKey = unknownRequestedModelID
				}
			}
		} else if resolved, ok := idx.lookup(key); ok {
			newKey = resolved.id
		} else if hasNonZeroNumber(value) {
			newKey = unknownRequestedModelID
		}
		if newKey == "" {
			continue
		}
		if existing, ok := merged[newKey]; ok {
			if mergeNumericAggregate(existing, value) {
				hasTPS[newKey] = true
			}
			continue
		}
		merged[newKey] = value
		if _, present := value["tps"]; present {
			hasTPS[newKey] = true
		}
	}
	for key, value := range merged {
		if hasTPS[key] {
			setRecomputedTPS(value)
		}
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("%w: encode series model map: %v", ErrUpstream, err)
	}
	return encoded, nil
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

// weightedStat accumulates a value averaged with explicit weights. Entries
// without a usable weight fall back to weight 1.
type weightedStat struct {
	sum       float64
	weightSum float64
	seen      bool
}

func (s *weightedStat) add(value, weight float64) {
	if weight <= 0 {
		weight = 1
	}
	s.sum += value * weight
	s.weightSum += weight
	s.seen = true
}

func (s *weightedStat) value() (float64, bool) {
	if !s.seen || s.weightSum <= 0 {
		return 0, false
	}
	return s.sum / s.weightSum, true
}

func weightedTPSWeight(entry map[string]any) float64 {
	if tpsN, ok := asNumber(entry["tps_n"]); ok && tpsN > 0 {
		return tpsN
	}
	if requests, ok := asNumber(entry["requests"]); ok && requests > 0 {
		return requests
	}
	return 1
}

func weightedRequestWeight(entry map[string]any) float64 {
	if requests, ok := asNumber(entry["requests"]); ok && requests > 0 {
		return requests
	}
	return 1
}

// speedAggregate merges entries of the same requested model (or provider +
// requested model): counters are summed, tps is a tps_n-weighted average, and
// ttft_ms/ms are requests-weighted averages.
type speedAggregate struct {
	entry        map[string]any
	requests     any
	hasRequests  bool
	tpsN         any
	hasTPSN      bool
	tps          weightedStat
	ttft         weightedStat
	ms           weightedStat
	extraNumeric map[string]any
}

var speedIdentityKeys = map[string]bool{
	"model": true, "name": true, "model_name": true,
	"requests": true, "tps": true, "tps_n": true, "ttft_ms": true, "ms": true,
}

func newSpeedAggregate(entry map[string]any) *speedAggregate {
	agg := &speedAggregate{entry: map[string]any{}, extraNumeric: map[string]any{}}
	for key, value := range entry {
		switch key {
		case "model", "name", "model_name", "provider", "provider_name", "icon", "asked":
			continue
		}
		if _, ok := asNumber(value); ok {
			// Numeric fields (including extra counters such as tries/failed/
			// swapped) are accumulated by add entry by entry.
			continue
		}
		agg.entry[key] = value
	}
	return agg
}

func (a *speedAggregate) add(entry map[string]any) {
	if value, ok := entry["requests"]; ok {
		if a.hasRequests {
			if merged, mergedOK := addNumbers(a.requests, value); mergedOK {
				a.requests = merged
			}
		} else {
			a.requests = value
			a.hasRequests = true
		}
	}
	if value, ok := entry["tps_n"]; ok {
		if a.hasTPSN {
			if merged, mergedOK := addNumbers(a.tpsN, value); mergedOK {
				a.tpsN = merged
			}
		} else {
			a.tpsN = value
			a.hasTPSN = true
		}
	}
	if value, ok := asNumber(entry["tps"]); ok {
		a.tps.add(value, weightedTPSWeight(entry))
	}
	if value, ok := asNumber(entry["ttft_ms"]); ok {
		a.ttft.add(value, weightedRequestWeight(entry))
	}
	if value, ok := asNumber(entry["ms"]); ok {
		a.ms.add(value, weightedRequestWeight(entry))
	}
	for key, value := range entry {
		if speedIdentityKeys[key] {
			continue
		}
		if _, ok := asNumber(value); !ok {
			continue
		}
		if existing, exists := a.extraNumeric[key]; exists {
			if merged, mergedOK := addNumbers(existing, value); mergedOK {
				a.extraNumeric[key] = merged
			}
		} else {
			a.extraNumeric[key] = value
		}
	}
}

func (a *speedAggregate) materialize() map[string]any {
	out := map[string]any{}
	for key, value := range a.entry {
		out[key] = value
	}
	for key, value := range a.extraNumeric {
		out[key] = value
	}
	if a.hasRequests {
		out["requests"] = a.requests
	}
	if a.hasTPSN {
		out["tps_n"] = a.tpsN
	}
	if value, ok := a.tps.value(); ok {
		out["tps"] = cleanNumber(value)
	}
	if value, ok := a.ttft.value(); ok {
		out["ttft_ms"] = cleanNumber(value)
	}
	if value, ok := a.ms.value(); ok {
		out["ms"] = cleanNumber(value)
	}
	return out
}

// usableSpeedEntry reports whether an unmapped speed entry carries data.
// Entries whose explicit requests counter is zero are dropped; entries with
// data are routed to the sanitized unknown bucket.
func usableSpeedEntry(entry map[string]any) bool {
	requests, hasRequests := asNumber(entry["requests"])
	if hasRequests && requests <= 0 {
		return false
	}
	return hasNonZeroNumber(entry)
}

func transformSpeeds(raw json.RawMessage, idx *usageModelIndex) (json.RawMessage, error) {
	items, err := decodeUsageItems(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: decode speeds: %v", ErrUpstream, err)
	}
	merged := map[string]*speedAggregate{}
	labels := map[string]string{}
	order := []string{}
	for _, item := range items {
		entry, err := decodeUsageObject(item)
		if err != nil {
			return nil, fmt.Errorf("%w: decode speeds entry: %v", ErrUpstream, err)
		}
		scrubModelAliases(entry, false)
		delete(entry, "model_name")
		originalModel := strings.TrimSpace(asString(entry["model"]))
		ref, mapped := idx.lookup(originalModel)
		if !mapped {
			if !usableSpeedEntry(entry) {
				continue
			}
			ref = requestedModel{id: unknownRequestedModelID, label: unknownRequestedModelName}
		}
		agg, ok := merged[ref.id]
		if !ok {
			agg = newSpeedAggregate(entry)
			merged[ref.id] = agg
			labels[ref.id] = ref.label
			order = append(order, ref.id)
		}
		agg.add(entry)
	}
	result := make([]map[string]any, 0, len(order))
	for _, id := range order {
		out := merged[id].materialize()
		out["model"] = id
		out["name"] = labels[id]
		result = append(result, out)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("%w: encode speeds: %v", ErrUpstream, err)
	}
	return encoded, nil
}

type providerSpeedKey struct {
	provider string
	model    string
}

type providerSpeedAggregate struct {
	speed        *speedAggregate
	provider     string
	providerName string
	icon         any
	hasIcon      bool
	model        string
	label        string
	asked        any
	hasAsked     bool
}

func transformProviderSpeeds(raw json.RawMessage, idx *usageModelIndex) (json.RawMessage, error) {
	items, err := decodeUsageItems(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: decode provider_speeds: %v", ErrUpstream, err)
	}
	merged := map[providerSpeedKey]*providerSpeedAggregate{}
	order := []providerSpeedKey{}
	for _, item := range items {
		entry, err := decodeUsageObject(item)
		if err != nil {
			return nil, fmt.Errorf("%w: decode provider_speeds entry: %v", ErrUpstream, err)
		}
		scrubModelAliases(entry, false)
		delete(entry, "model_name")
		provider := strings.TrimSpace(asString(entry["provider"]))
		providerName := strings.TrimSpace(asString(entry["provider_name"]))
		originalModel := strings.TrimSpace(asString(entry["model"]))
		ref, mapped := idx.lookup(originalModel)
		if !mapped {
			if !usableSpeedEntry(entry) {
				continue
			}
			ref = requestedModel{id: unknownRequestedModelID, label: unknownRequestedModelName}
		}
		// asked is model-sensitive: project each asked model to its requested
		// model when possible, otherwise drop the field.
		if asked, exists := entry["asked"]; exists {
			if mappedAsked, okAsked := mapAskedModels(asked, idx); okAsked {
				entry["asked"] = mappedAsked
			} else {
				delete(entry, "asked")
			}
		}
		k := providerSpeedKey{provider: provider, model: ref.id}
		ps, ok := merged[k]
		if !ok {
			ps = &providerSpeedAggregate{
				speed:        newSpeedAggregate(entry),
				provider:     provider,
				providerName: providerName,
				model:        ref.id,
				label:        ref.label,
			}
			if icon, exists := entry["icon"]; exists {
				ps.icon = icon
				ps.hasIcon = true
			}
			if asked, exists := entry["asked"]; exists {
				ps.asked = asked
				ps.hasAsked = true
			}
			merged[k] = ps
			order = append(order, k)
		} else {
			if ps.providerName == "" && providerName != "" {
				ps.providerName = providerName
			}
			if !ps.hasIcon {
				if icon, exists := entry["icon"]; exists {
					ps.icon = icon
					ps.hasIcon = true
				}
			}
			if !ps.hasAsked {
				if asked, exists := entry["asked"]; exists {
					ps.asked = asked
					ps.hasAsked = true
				}
			}
		}
		ps.speed.add(entry)
	}
	result := make([]map[string]any, 0, len(order))
	for _, k := range order {
		ps := merged[k]
		out := ps.speed.materialize()
		out["model"] = ps.model
		out["name"] = ps.label
		out["provider"] = ps.provider
		if ps.providerName != "" {
			out["provider_name"] = ps.providerName
		}
		if ps.hasIcon {
			out["icon"] = ps.icon
		}
		if ps.hasAsked {
			out["asked"] = ps.asked
		}
		result = append(result, out)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("%w: encode provider_speeds: %v", ErrUpstream, err)
	}
	return encoded, nil
}

func mapAskedModels(asked any, idx *usageModelIndex) (any, bool) {
	switch typed := asked.(type) {
	case string:
		ref, ok := idx.lookup(typed)
		if !ok {
			return nil, false
		}
		return ref.id, true
	case []any:
		out := make([]any, 0, len(typed))
		for _, part := range typed {
			ref, ok := idx.lookup(asString(part))
			if !ok {
				return nil, false
			}
			out = append(out, ref.id)
		}
		return out, true
	default:
		return nil, false
	}
}
