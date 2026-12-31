//go:build !(android || ios)

package gui

import "go2tv.app/go2tv/v3/soapcalls"

// heldCast is a converted DLNA cast that was stopped because its TV refused to
// pause it. Play starts it over from where it was.
type heldCast struct {
	tv      *soapcalls.TVPayload
	device  devType
	seconds int
}

// holdDLNACast stops the cast of tv in place of a pause. Call it off the UI thread.
func (s *FyneScreen) holdDLNACast(tv *soapcalls.TVPayload) {
	held := &heldCast{tv: tv, device: s.dlnaCastTarget(tv).device}
	held.seconds, _ = s.displayedResumeProgress()
	tv.Log().Debug("", "Method", "DLNAPause", "Action", "Hold", "Offset", held.seconds)
	stopAction(s)
	s.heldCast.Store(held)
}

// resumeHeldCast goes on with held, unless another file or device was selected
// since. Call it off the UI thread.
func (s *FyneScreen) resumeHeldCast(held *heldCast) {
	if s.dlnaMediaSelected(held.tv) && s.selectedDevice.addr == held.device.addr {
		restartDLNATranscode(s, held.tv, held.seconds, s.seekEpoch.Load())
		return
	}
	playAction(s)
}
