package service

import "context"

func (s *ChannelMonitorV2Service) attachCapability(ctx context.Context, matrix *ChannelMonitorV2Matrix, cfg *ChannelMonitorV2Config, filter ChannelMonitorV2Filter, admin bool) {
	if matrix == nil {
		return
	}
	for i := range matrix.Items {
		matrix.Items[i].Capability = nil
	}
	if s.capability == nil || len(cfg.AuthenticityBindings) == 0 {
		return
	}
	if !admin && (s.settings == nil || !s.settings.GetChannelMonitorRuntime(ctx).ShowAuthenticity) {
		return
	}
	ids := make(map[int64]bool)
	for _, row := range matrix.Items {
		for _, binding := range cfg.AuthenticityBindings {
			if row.GroupID != nil && row.Platform == binding.Platform && *row.GroupID == binding.GroupID && row.Model != ChannelMonitorV2OtherModel {
				ids[binding.MonitorID] = true
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	sources := s.capability.capabilitySources(ctx, ids)
	for i := range matrix.Items {
		row := &matrix.Items[i]
		// A platform-wide aggregate can contain several groups. Never attribute
		// the result of one channel to that aggregate or to __other__ models.
		if row.GroupID == nil || row.Model == ChannelMonitorV2OtherModel {
			continue
		}
		for _, binding := range cfg.AuthenticityBindings {
			if binding.Platform != row.Platform || binding.GroupID != *row.GroupID {
				continue
			}
			source, ok := sources[binding.MonitorID]
			if !ok || source.Provider != row.Platform || source.Summary == nil {
				continue
			}
			if row.Model != "" && row.Model != source.Summary.Model {
				continue
			}
			if len(filter.Models) > 0 {
				selected := false
				for _, model := range filter.Models {
					selected = selected || model == source.Summary.Model
				}
				if !selected {
					continue
				}
			}
			row.Capability = source.Summary
			break
		}
	}
}
