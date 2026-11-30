package schema

import (
	"time"

	"github.com/Wei-Shaw/sub2api/ent/schema/mixins"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ChannelMonitorAuthenticityCheck stores one model authenticity/capability
// probe. It is intentionally separate from health history because one check
// consists of multiple upstream requests and has different verdict semantics.
type ChannelMonitorAuthenticityCheck struct { ent.Schema }

func (ChannelMonitorAuthenticityCheck) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "channel_monitor_authenticity_checks"}}
}

func (ChannelMonitorAuthenticityCheck) Mixin() []ent.Mixin { return []ent.Mixin{mixins.TimeMixin{}} }

func (ChannelMonitorAuthenticityCheck) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("monitor_id"),
		field.String("model").NotEmpty().MaxLen(200),
		field.Enum("verdict").Values("authentic", "suspicious", "counterfeit", "unknown"),
		field.Int("score").Range(0, 100),
		field.JSON("signals", []map[string]any{}),
		field.Int("latency_ms").Optional().Nillable(),
		field.Float("cost").Default(0).SchemaType(map[string]string{dialect.Postgres: "numeric(20,10)"}),
		field.Time("checked_at").Default(time.Now),
	}
}

func (ChannelMonitorAuthenticityCheck) Edges() []ent.Edge {
	return []ent.Edge{edge.From("monitor", ChannelMonitor.Type).Ref("authenticity_checks").Field("monitor_id").Unique().Required()}
}

func (ChannelMonitorAuthenticityCheck) Indexes() []ent.Index {
	return []ent.Index{index.Fields("monitor_id", "model", "checked_at"), index.Fields("checked_at")}
}
