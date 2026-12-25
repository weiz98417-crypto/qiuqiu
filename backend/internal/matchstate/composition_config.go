package matchstate

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"time"
)

// Reuse the caller's transaction for configuration and roster reads. Acquiring
// another pool connection while holding a match lock can deadlock a small pool.
func readMatchConfig(ctx context.Context, queryer postgresConflictQueryer, matchID string) (MatchConfig, error) {
	var config MatchConfig
	var kickoff *time.Time
	var automationJSON []byte
	var statsJSON []byte
	var integrityJSON []byte
	var updatedAt time.Time
	var lifecycle string
	err := queryer.QueryRow(ctx, `
		SELECT id, home_team, away_team, competition, kickoff, round, venue, referee,
			home_coach, away_coach, home_formation, away_formation, stats,
			automation, integrity, lifecycle, updated_at
		FROM matches
		WHERE id = $1
	`, matchID).Scan(
		&config.MatchID, &config.HomeTeam, &config.AwayTeam, &config.Competition, &kickoff,
		&config.Round, &config.Venue, &config.Referee, &config.HomeCoach, &config.AwayCoach,
		&config.HomeFormation, &config.AwayFormation, &statsJSON, &automationJSON, &integrityJSON,
		&lifecycle, &updatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return normalizeConfig(matchID, MatchConfig{}), nil
	}
	if err != nil {
		return MatchConfig{}, err
	}
	if kickoff != nil {
		config.Kickoff = kickoff.Format(time.RFC3339)
	}
	if len(automationJSON) > 0 {
		_ = json.Unmarshal(automationJSON, &config.Automation)
	}
	if len(statsJSON) > 0 {
		_ = json.Unmarshal(statsJSON, &config.Stats)
	}
	if len(integrityJSON) > 0 {
		_ = json.Unmarshal(integrityJSON, &config.Integrity)
	}
	config.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
	config.Lifecycle = lifecycle
	config.HomePlayers, err = readMatchPlayers(ctx, queryer, matchID, "home")
	if err != nil {
		return MatchConfig{}, err
	}
	config.AwayPlayers, err = readMatchPlayers(ctx, queryer, matchID, "away")
	if err != nil {
		return MatchConfig{}, err
	}
	return normalizeConfig(matchID, config), nil
}

func readMatchPlayers(ctx context.Context, queryer postgresRowsQueryer, matchID, teamID string) ([]Player, error) {
	rows, err := queryer.Query(ctx, `SELECT number,name,position,lineup FROM match_players WHERE match_id=$1 AND team_id=$2 ORDER BY id ASC`, matchID, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	players := []Player{}
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.Number, &p.Name, &p.Position, &p.Lineup); err != nil {
			return nil, err
		}
		players = append(players, p)
	}
	return players, rows.Err()
}
