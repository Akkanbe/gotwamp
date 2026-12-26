//declscope:namespace fixtures

package fixtures

import "testing"

// twampy describes the captures of the runs with nokia/twampy. It sends with
// TTL 64 and TOS 0x88 unless told otherwise. Its responder has no Sender TTL:
// octet 40 is a zero of its padding, where there is any.
var twampy = map[string]capture{
	// gotwamp's Session-Sender with twampy responder.
	"TestGotwampToResponder-ipv4-responder_padding_3-41":               {reply: 41, seqs: []uint32{0, 1, 99}, tos: 0x88, ipTTL: 64},
	"TestGotwampToResponder-ipv4-responder_padding_3_padding_0-14":     {reply: 41, seqs: []uint32{0, 1, 99}, tos: 0x88, ipTTL: 64},
	"TestGotwampToResponder-ipv4-dscp_ef_responder_tos_40-41":          {reply: 41, seqs: []uint32{0, 1, 99}, tos: 40, ipTTL: 64},
	"TestResponderShortReplies-ipv4-responder_padding_0-padding_27-41": {reply: 38, tos: 0x88, ipTTL: 64},
	"TestResponderShortReplies-ipv4-responder_padding_0-padding_0-14":  {reply: 38, tos: 0x88, ipTTL: 64},
	"TestResponderShortReplies-ipv4-responder_padding_2-padding_27-41": {reply: 40, tos: 0x88, ipTTL: 64},
	"TestResponderShortReplies-ipv4-responder_padding_2-padding_0-14":  {reply: 40, tos: 0x88, ipTTL: 64},
	// twampy sender with gotwampd's Light reflector.
	"TestSenderToGotwampd-ipv4-defaults-14":    {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 64, tos: 0x88, ipTTL: 64},
	"TestSenderToGotwampd-ipv4-padding_27-41":  {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 64, tos: 0x88, ipTTL: 64},
	"TestSenderToGotwampd-ipv4-tos_184-14":     {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 64, tos: 184, ipTTL: 64},
	"TestSenderToGotwampd-ipv4-dscp_ef-14":     {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 64, tos: 46, ipTTL: 64},
	"TestSenderToGotwampd-ipv4-copy_sender-14": {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 64, tos: 0x88, ipTTL: 64},
	// Two runs of 10 packets from one port: the last request is number 9.
	"TestSenderSamePort-ipv4-per_flow-14":    {reply: 41, seqs: []uint32{0, 1, 19}, ttl: 64, tos: 0x88, ipTTL: 64},
	"TestSenderSamePort-ipv4-copy_sender-14": {reply: 41, seqs: []uint32{0, 1, 9}, ttl: 64, tos: 0x88, ipTTL: 64},
}

// TestTwampy decodes each capture and checks what it shows.
func TestTwampy(t *testing.T) { checkCaptures(t, "twampy", twampy) }
