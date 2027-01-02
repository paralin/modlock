package anim

import (
	"encoding/binary"
	"path"
	"slices"
	"strings"

	"github.com/pkg/errors"
)

// MaxAnimGraphs bounds recursive .vnmgraph_c RERL traversal.
const MaxAnimGraphs = 256

// ParseRERL decodes a Source 2 RERL (external resource list) block into its
// referenced resource paths.
func ParseRERL(block []byte) ([]string, error) {
	if len(block) < 8 {
		return nil, errors.New("anim: truncated RERL header")
	}
	tableOff := int(binary.LittleEndian.Uint32(block[0:4]))
	count := int(binary.LittleEndian.Uint32(block[4:8]))
	if count == 0 {
		return nil, nil
	}
	if tableOff < 0 || count < 0 || tableOff+count*16 > len(block) {
		return nil, errors.New("anim: truncated RERL entry table")
	}
	out := make([]string, 0, count)
	for i := range count {
		entryPos := tableOff + i*16
		nameOff := int(binary.LittleEndian.Uint32(block[entryPos+8 : entryPos+12]))
		strPos := entryPos + 8 + nameOff
		if strPos < 0 || strPos >= len(block) {
			return nil, errors.New("anim: RERL string offset out of range")
		}
		nul := strPos
		for nul < len(block) && block[nul] != 0 {
			nul++
		}
		out = append(out, string(block[strPos:nul]))
	}
	return out, nil
}

// DiscoverClips recursively walks RERL blocks starting from initialGraphs
// (capped at MaxAnimGraphs = 256) to collect .vnmclip paths matching the
// model's melee/ranged family. When the graph walk yields no Run clip, it
// falls back to scanning <dir(model)>/clips/*.vnmclip_c and
// <dir(skeleton)>/clips/*.vnmclip_c from listEntries, skipping '+' variations.
func DiscoverClips(
	initialGraphs []string,
	modelPath, skeletonPath string,
	readRERL func(graphPath string) ([]string, error),
	listEntries func() []string,
) []string {
	modelIsMelee := strings.Contains(strings.ToLower(modelPath), "melee")
	visited := make(map[string]bool)
	queue := make([]string, 0, len(initialGraphs))
	for _, g := range initialGraphs {
		if g != "" {
			queue = append(queue, ensureCompiledSuffix(g))
		}
	}

	clipSet := make(map[string]bool)
	var clips []string
	addClip := func(p string) {
		norm := strings.ToLower(p)
		if strings.Contains(norm, "melee") != modelIsMelee {
			return
		}
		if !clipSet[norm] {
			clipSet[norm] = true
			clips = append(clips, p)
		}
	}

	// Recursive BFS over .vnmgraph_c RERL references, capped at 256 graphs.
	for len(queue) > 0 && len(visited) < MaxAnimGraphs {
		cur := queue[0]
		queue = queue[1:]
		norm := strings.ToLower(cur)
		if visited[norm] {
			continue
		}
		visited[norm] = true
		if readRERL == nil {
			continue
		}
		refs, err := readRERL(cur)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			lower := strings.ToLower(ref)
			switch {
			case strings.HasSuffix(lower, ".vnmclip") || strings.HasSuffix(lower, ".vnmclip_c"):
				addClip(ref)
			case strings.HasSuffix(lower, ".vnmgraph") || strings.HasSuffix(lower, ".vnmgraph_c"):
				next := ensureCompiledSuffix(ref)
				if !visited[strings.ToLower(next)] && len(visited)+len(queue) < MaxAnimGraphs {
					queue = append(queue, next)
				}
			}
		}
	}

	// Creep fallback: when no Run clip was found in the graphs, scan
	// <dir(model)>/clips/*.vnmclip_c and <dir(skeleton)>/clips/*.vnmclip_c,
	// skipping '+' variation files.
	if _, hasRun := SelectClip(clips, "run"); !hasRun && listEntries != nil {
		prefixes := make([]string, 0, 2)
		if modelPath != "" {
			prefixes = append(prefixes, strings.ToLower(path.Dir(modelPath))+"/clips/")
		}
		if skeletonPath != "" {
			p := strings.ToLower(path.Dir(skeletonPath)) + "/clips/"
			if !slices.Contains(prefixes, p) {
				prefixes = append(prefixes, p)
			}
		}
		for _, entry := range listEntries() {
			lower := strings.ToLower(entry)
			if !strings.HasSuffix(lower, ".vnmclip_c") || strings.Contains(path.Base(lower), "+") {
				continue
			}
			for _, pref := range prefixes {
				if strings.HasPrefix(lower, pref) {
					if !clipSet[lower] {
						clipSet[lower] = true
						clips = append(clips, entry)
					}
					break
				}
			}
		}
	}
	return clips
}

// SelectClip chooses the best matching clip path for name from clips:
// prefers exact /<name>.vnmclip(_c), then _<name>.vnmclip(_c) excluding
// knockdown, melee, and ability.
func SelectClip(clips []string, name string) (string, bool) {
	target := strings.ToLower(name)
	exactA := "/" + target + ".vnmclip"
	exactB := "/" + target + ".vnmclip_c"
	suffixA := "_" + target + ".vnmclip"
	suffixB := "_" + target + ".vnmclip_c"

	for _, c := range clips {
		lower := strings.ToLower(c)
		if strings.HasSuffix(lower, exactA) || strings.HasSuffix(lower, exactB) {
			return c, true
		}
	}
	for _, c := range clips {
		lower := strings.ToLower(c)
		if !strings.HasSuffix(lower, suffixA) && !strings.HasSuffix(lower, suffixB) {
			continue
		}
		if strings.Contains(lower, "knockdown") || strings.Contains(lower, "melee") || strings.Contains(lower, "ability") {
			continue
		}
		return c, true
	}
	return "", false
}

// ensureCompiledSuffix appends "_c" to a resource path when not already compiled.
func ensureCompiledSuffix(p string) string {
	if strings.HasSuffix(strings.ToLower(p), "_c") {
		return p
	}
	return p + "_c"
}
