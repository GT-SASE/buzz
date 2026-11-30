package notify

import buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"

// Proto is the notice as the contract sends it to an officer.
func (n Notice) Proto() *buzzv1.Notice {
	channel := map[Channel]buzzv1.NoticeChannel{
		ChannelPosted: buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED,
		ChannelFailed: buzzv1.NoticeChannel_NOTICE_CHANNEL_FAILED,
		ChannelOff:    buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF,
	}[n.Channel]
	return &buzzv1.Notice{Sent: n.Sent, Failed: n.Failed, Skipped: n.Skipped, Channel: channel}
}
