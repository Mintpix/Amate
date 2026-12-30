package ui

import (
	"fmt"
	"strings"

	"amate/internal/protocol"
)

const (
	gitLogPageSize   = 30
	gitLogMaxRows    = 500
	gitGraphMaxLanes = 12
)

type gitGraphRow struct {
	Commit      protocol.GitLogEntry
	Lane        int
	ParentLanes []int
	LaneCount   int
}

func projectGitGraph(commits []protocol.GitLogEntry) []gitGraphRow {
	commits = commits[:min(len(commits), gitLogMaxRows)]
	lanes := make([]string, 0, gitGraphMaxLanes)
	rows := make([]gitGraphRow, 0, len(commits))
	for i, commit := range commits {
		hash := commit.Hash
		if hash == "" {
			hash = fmt.Sprintf("row:%d", i)
		}
		var lane int
		lanes, lane = reserveGitLane(lanes, hash)
		laneCount := len(lanes)
		lanes, parentLanes := assignGitParents(lanes, lane, hash, commit.Parents)
		rows = append(rows, gitGraphRow{
			Commit: commit, Lane: lane, ParentLanes: parentLanes,
			LaneCount: max(laneCount, len(lanes)),
		})
	}
	return rows
}

func reserveGitLane(lanes []string, hash string) ([]string, int) {
	if lane := gitLaneIndex(lanes, hash); lane >= 0 {
		return lanes, lane
	}
	for i, occupied := range lanes {
		if occupied == "" {
			lanes[i] = hash
			return lanes, i
		}
	}
	if len(lanes) < gitGraphMaxLanes {
		lanes = append(lanes, hash)
		return lanes, len(lanes) - 1
	}
	lanes[len(lanes)-1] = hash
	return lanes, len(lanes) - 1
}

func assignGitParents(lanes []string, lane int, hash string, parents []string) ([]string, []int) {
	parentLanes := make([]int, 0, len(parents))
	seenParents := make(map[string]struct{}, len(parents))
	for _, parent := range parents {
		if parent == "" {
			continue
		}
		if _, seen := seenParents[parent]; seen {
			continue
		}
		seenParents[parent] = struct{}{}
		parentLane := gitLaneIndex(lanes, parent)
		if parentLane < 0 {
			if len(parentLanes) == 0 && lanes[lane] == hash {
				parentLane = lane
			} else {
				var ok bool
				lanes, parentLane, ok = findFreeGitLane(lanes, lane)
				if !ok {
					continue
				}
			}
		}
		parentLanes = append(parentLanes, parentLane)
	}
	if len(parentLanes) == 0 {
		lanes[lane] = ""
		return lanes, parentLanes
	}
	if lanes[lane] == hash {
		lanes[lane] = ""
	}
	for i, parent := range uniqueParents(parents) {
		if i >= len(parentLanes) {
			break
		}
		if lanes[parentLanes[i]] == "" {
			lanes[parentLanes[i]] = parent
		}
	}
	return lanes, parentLanes
}

func uniqueParents(parents []string) []string {
	out := make([]string, 0, len(parents))
	seen := make(map[string]struct{}, len(parents))
	for _, parent := range parents {
		if parent == "" {
			continue
		}
		if _, ok := seen[parent]; ok {
			continue
		}
		seen[parent] = struct{}{}
		out = append(out, parent)
	}
	return out
}

func findFreeGitLane(lanes []string, exclude int) ([]string, int, bool) {
	for i, occupied := range lanes {
		if i != exclude && occupied == "" {
			return lanes, i, true
		}
	}
	if len(lanes) < gitGraphMaxLanes {
		lanes = append(lanes, "")
		return lanes, len(lanes) - 1, true
	}
	return lanes, 0, false
}

func gitLaneIndex(lanes []string, hash string) int {
	for i, lane := range lanes {
		if lane == hash {
			return i
		}
	}
	return -1
}

func gitGraphGutterWidth(rows []gitGraphRow) float32 {
	lanes := 1
	for _, row := range rows {
		lanes = max(lanes, row.LaneCount, row.Lane+1)
		for _, parent := range row.ParentLanes {
			lanes = max(lanes, parent+1)
		}
	}
	return min(float32(lanes*10+6), 40)
}

func gitGraphGlyphs(row gitGraphRow) string {
	count := max(row.LaneCount, row.Lane+1)
	for _, lane := range row.ParentLanes {
		count = max(count, lane+1)
	}
	count = min(max(count, 1), gitGraphMaxLanes)
	glyphs := make([]rune, count)
	for i := range glyphs {
		glyphs[i] = '│'
	}
	if row.Lane >= 0 && row.Lane < count {
		glyphs[row.Lane] = '●'
	}
	for _, lane := range row.ParentLanes {
		if lane == row.Lane || lane < 0 || lane >= count {
			continue
		}
		if lane < row.Lane {
			glyphs[lane] = '╱'
		} else {
			glyphs[lane] = '╲'
		}
	}
	return string(glyphs)
}

func filterGitLog(commits []protocol.GitLogEntry, query string) []protocol.GitLogEntry {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return commits
	}
	filtered := make([]protocol.GitLogEntry, 0, len(commits))
	for _, commit := range commits {
		if gitCommitMatches(commit, query) {
			filtered = append(filtered, commit)
		}
	}
	return filtered
}

func gitCommitMatches(commit protocol.GitLogEntry, query string) bool {
	fields := []string{commit.Hash, commit.ShortHash, commit.Subject, commit.Author, commit.Date.Format("2006-01-02")}
	fields = append(fields, commit.Refs...)
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	return false
}

func reconcileGitLog(previous, incoming []protocol.GitLogEntry) []protocol.GitLogEntry {
	merged := make([]protocol.GitLogEntry, 0, min(len(incoming), gitLogMaxRows))
	seen := make(map[string]struct{}, len(incoming))
	for _, entry := range incoming {
		merged = appendUniqueGitCommit(merged, seen, entry, true)
	}
	for _, entry := range previous {
		merged = appendUniqueGitCommit(merged, seen, entry, false)
	}
	return merged
}

func appendUniqueGitCommit(merged []protocol.GitLogEntry, seen map[string]struct{}, entry protocol.GitLogEntry, requireHash bool) []protocol.GitLogEntry {
	if len(merged) >= gitLogMaxRows {
		return merged
	}
	if entry.Hash == "" {
		if requireHash {
			merged = append(merged, entry)
		}
		return merged
	}
	if _, ok := seen[entry.Hash]; ok {
		return merged
	}
	seen[entry.Hash] = struct{}{}
	return append(merged, entry)
}

func nextGitLogLimit(current int) int {
	if current < gitLogPageSize {
		current = gitLogPageSize
	}
	if current >= gitLogMaxRows {
		return gitLogMaxRows
	}
	return min(current+gitLogPageSize, gitLogMaxRows)
}
