package actions

import (
	"testing"

	"github.com/madousho-ai/madoumaki/internal/telegram"
)

func TestChooseCallPicksTheTelegramMethod(t *testing.T) {
	cases := []struct {
		name             string
		action           string
		targetIsChannel  bool
		groupType        string
		muteChannelAsBan bool
		want             choice
	}{
		{
			name:      "kicking a user from a supergroup bans then unbans",
			action:    ActionKick,
			groupType: GroupTypeSupergroup,
			want:      choice{Call: telegram.CallRemove},
		},
		{
			name:      "kicking a user from a basic group uses ban, which only removes there",
			action:    ActionKick,
			groupType: GroupTypeGroup,
			want:      choice{Call: telegram.CallBan},
		},
		{
			name:      "muting in a basic group is unsupported by Telegram",
			action:    ActionMute,
			groupType: GroupTypeGroup,
			want:      choice{Reason: telegram.ReasonChatUnsupported},
		},
		{
			name:            "muting a channel identity with the switch off is refused",
			action:          ActionMute,
			targetIsChannel: true,
			groupType:       GroupTypeSupergroup,
			want:            choice{Reason: ReasonTargetUnsupported},
		},
		{
			name:             "muting a channel identity with the switch on bans the sender chat",
			action:           ActionMute,
			targetIsChannel:  true,
			groupType:        GroupTypeSupergroup,
			muteChannelAsBan: true,
			want:             choice{Call: telegram.CallBanSenderChat, Effective: ActionBan},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := chooseCall(tc.action, tc.targetIsChannel, tc.groupType, tc.muteChannelAsBan)
			if got != tc.want {
				t.Errorf("chooseCall(%q, %v, %q, %v) = %+v, want %+v", tc.action, tc.targetIsChannel, tc.groupType, tc.muteChannelAsBan, got, tc.want)
			}
		})
	}
}
