package ble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"kindleiot/internal/config"
)

// ChihirosStatus reports the current configuration and last-known state of the Chihiros aquarium LED.
type ChihirosStatus struct {
	Enabled      bool   `json:"enabled"`
	Name         string `json:"name"`
	MAC          string `json:"mac"`
	AddrType     string `json:"addr_type"`
	Channels     int    `json:"channels"`
	Mode         string `json:"mode"` // unknown, manual, auto
	ManualLevels []int  `json:"manual_levels"`
	Sunrise      string `json:"sunrise"`
	Sunset       string `json:"sunset"`
	RampMinutes  int    `json:"ramp_minutes"`
	AutoLevels   []int  `json:"auto_levels"`
	Weekdays     int    `json:"weekdays"`
	Busy         bool   `json:"busy"`
	LastSyncAt   string `json:"last_sync_at,omitempty"`
	LastError    string `json:"last_error,omitempty"`
}

type chihirosRuntime struct {
	mu           sync.Mutex
	cfg          config.ChihirosConfig
	mode         string
	manualLevels []int
	busy         bool
	lastSyncAt   time.Time
	lastError    string
	onChange     func()
}

func normalizeChihirosCfg(cfg config.ChihirosConfig) config.ChihirosConfig {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "Akvárium"
	}
	if cfg.Channels <= 0 {
		cfg.Channels = 1
	} else if cfg.Channels > 4 {
		cfg.Channels = 4
	}
	if strings.TrimSpace(cfg.AddrType) == "" {
		cfg.AddrType = "random"
	}
	if strings.TrimSpace(cfg.Sunrise) == "" {
		cfg.Sunrise = "09:00"
	}
	if strings.TrimSpace(cfg.Sunset) == "" {
		cfg.Sunset = "19:00"
	}
	if cfg.RampMinutes < 0 {
		cfg.RampMinutes = 0
	} else if cfg.RampMinutes > 180 {
		cfg.RampMinutes = 180
	}
	if cfg.Weekdays <= 0 || cfg.Weekdays > 0x7F {
		cfg.Weekdays = 0x7F
	}
	if len(cfg.AutoLevels) == 0 {
		cfg.AutoLevels = []int{80}
	}
	cfg.AutoLevels = NormalizeChihirosLevels(cfg.Channels, cfg.AutoLevels)
	return cfg
}

// ConfigureChihiros updates the Chihiros LED configuration and optional UI change callback.
func (s *Service) ConfigureChihiros(cfg config.ChihirosConfig, onChange func()) {
	norm := normalizeChihirosCfg(cfg)
	s.chihiros.mu.Lock()
	s.chihiros.cfg = norm
	if onChange != nil {
		s.chihiros.onChange = onChange
	}
	if s.chihiros.mode == "" {
		s.chihiros.mode = "unknown"
	}
	if len(s.chihiros.manualLevels) != norm.Channels {
		s.chihiros.manualLevels = NormalizeChihirosLevels(norm.Channels, s.chihiros.manualLevels)
	}
	s.chihiros.mu.Unlock()
}

// ChihirosStatus returns a thread-safe snapshot of the Chihiros controller state.
func (s *Service) ChihirosStatus() ChihirosStatus {
	s.chihiros.mu.Lock()
	defer s.chihiros.mu.Unlock()
	cfg := normalizeChihirosCfg(s.chihiros.cfg)
	mode := s.chihiros.mode
	if mode == "" {
		mode = "unknown"
	}
	man := append([]int(nil), NormalizeChihirosLevels(cfg.Channels, s.chihiros.manualLevels)...)
	auto := append([]int(nil), cfg.AutoLevels...)
	var lastSync string
	if !s.chihiros.lastSyncAt.IsZero() {
		lastSync = s.chihiros.lastSyncAt.Format("15:04:05")
	}
	return ChihirosStatus{
		Enabled:      cfg.Enabled,
		Name:         cfg.Name,
		MAC:          cfg.MAC,
		AddrType:     cfg.AddrType,
		Channels:     cfg.Channels,
		Mode:         mode,
		ManualLevels: man,
		Sunrise:      cfg.Sunrise,
		Sunset:       cfg.Sunset,
		RampMinutes:  cfg.RampMinutes,
		AutoLevels:   auto,
		Weekdays:     cfg.Weekdays,
		Busy:         s.chihiros.busy,
		LastSyncAt:   lastSync,
		LastError:    s.chihiros.lastError,
	}
}

func (s *Service) runChihirosTx(ctx context.Context, fn func(cfg config.ChihirosConfig) (frames [][]byte, newMode string, newManual []int, err error)) error {
	s.chihiros.mu.Lock()
	if s.chihiros.busy {
		s.chihiros.mu.Unlock()
		return errors.New("Chihiros BLE transaction already in progress")
	}
	cfg := normalizeChihirosCfg(s.chihiros.cfg)
	if !cfg.Enabled {
		s.chihiros.mu.Unlock()
		return errors.New("Chihiros control is disabled")
	}
	if strings.TrimSpace(cfg.MAC) == "" {
		s.chihiros.mu.Unlock()
		return errors.New("Chihiros MAC address is not configured")
	}
	s.chihiros.busy = true
	cb := s.chihiros.onChange
	s.chihiros.mu.Unlock()
	if cb != nil {
		cb()
	}

	frames, newMode, newManual, buildErr := fn(cfg)
	var txErr error
	if buildErr != nil {
		txErr = buildErr
	} else {
		txErr = s.WriteGATTBatch(ctx, cfg.MAC, cfg.AddrType, []string{ChihirosUARTRXUUID, ChihirosHM10RXUUID}, frames)
	}

	s.chihiros.mu.Lock()
	s.chihiros.busy = false
	if txErr != nil {
		s.chihiros.lastError = txErr.Error()
	} else {
		s.chihiros.lastError = ""
		s.chihiros.lastSyncAt = time.Now()
		if newMode != "" {
			s.chihiros.mode = newMode
		}
		if newManual != nil {
			s.chihiros.manualLevels = newManual
		}
	}
	cb = s.chihiros.onChange
	s.chihiros.mu.Unlock()
	if cb != nil {
		cb()
	}
	return txErr
}

// SetChihirosManual switches the Chihiros controller to manual mode and sets channel brightness levels (0..100).
func (s *Service) SetChihirosManual(ctx context.Context, levels []int) error {
	return s.runChihirosTx(ctx, func(cfg config.ChihirosConfig) ([][]byte, string, []int, error) {
		norm := NormalizeChihirosLevels(cfg.Channels, levels)
		frames := BuildChihirosManualBatch(time.Now(), cfg.Channels, norm)
		return frames, "manual", norm, nil
	})
}

// SetChihirosAuto syncs the device clock and switches the Chihiros controller to Auto/Scene mode.
func (s *Service) SetChihirosAuto(ctx context.Context) error {
	return s.runChihirosTx(ctx, func(cfg config.ChihirosConfig) ([][]byte, string, []int, error) {
		return BuildChihirosAutoModeBatch(time.Now()), "auto", nil, nil
	})
}

// SyncChihirosSchedule syncs RTC, resets scenes, programs the configured daily sunrise/sunset schedule, and switches to Auto.
func (s *Service) SyncChihirosSchedule(ctx context.Context, override *config.ChihirosConfig) error {
	return s.runChihirosTx(ctx, func(cfg config.ChihirosConfig) ([][]byte, string, []int, error) {
		eff := cfg
		if override != nil {
			if strings.TrimSpace(override.Sunrise) != "" {
				eff.Sunrise = override.Sunrise
			}
			if strings.TrimSpace(override.Sunset) != "" {
				eff.Sunset = override.Sunset
			}
			if override.RampMinutes >= 0 {
				eff.RampMinutes = override.RampMinutes
			}
			if len(override.AutoLevels) > 0 {
				eff.AutoLevels = override.AutoLevels
			}
			if override.Weekdays > 0 && override.Weekdays <= 0x7F {
				eff.Weekdays = override.Weekdays
			}
			eff = normalizeChihirosCfg(eff)
		}
		srH, srM, err := ParseHHMM(eff.Sunrise)
		if err != nil {
			return nil, "", nil, fmt.Errorf("sunrise: %w", err)
		}
		ssH, ssM, err := ParseHHMM(eff.Sunset)
		if err != nil {
			return nil, "", nil, fmt.Errorf("sunset: %w", err)
		}
		frames := BuildChihirosScheduleBatch(
			time.Now(),
			srH, srM, ssH, ssM,
			byte(eff.RampMinutes),
			byte(eff.Weekdays),
			eff.Channels,
			eff.AutoLevels,
		)
		return frames, "auto", nil, nil
	})
}

// ExecuteChihirosAction runs a high-level action ("off", "manual", "auto", "schedule") from UI or rules.
func (s *Service) ExecuteChihirosAction(ctx context.Context, action string, level int) error {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "off":
		return s.SetChihirosManual(ctx, []int{0})
	case "auto":
		return s.SetChihirosAuto(ctx)
	case "schedule":
		return s.SyncChihirosSchedule(ctx, nil)
	default: // "manual" or "on"
		return s.SetChihirosManual(ctx, []int{level})
	}
}
