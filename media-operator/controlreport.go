package main

func sameControlScreen(a, b *ControlScreen) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Node == b.Node && a.Monitor == b.Monitor
}

func newestControlPlay(p *Player, plays []Play) *ControlPlay {
	var selected *Play
	for i := range plays {
		play := &plays[i]
		if play.Metadata.Namespace == p.Metadata.Namespace && playerName(play) == p.Metadata.Name && !finishedPhase(play.Status.Phase) && !play.Metadata.deleting() && (selected == nil || newerPlay(play, selected)) {
			selected = play
		}
	}
	if selected == nil {
		return nil
	}
	return &ControlPlay{Name: selected.Metadata.Name, UID: selected.Metadata.UID, Phase: selected.Status.Phase}
}

func (o *operator) controlScreen(p *Player, play *ControlPlay) *ControlScreen {
	ns := p.Metadata.Namespace
	idle, allocated := o.screenLookup().screenFor(p)
	var playing screen
	if play != nil {
		claim, err := o.view.ResourceClaim(ns, claimName(play.Name))
		if err == nil && claim.Status != nil && claim.Status.Allocation != nil {
			for _, result := range claim.Status.Allocation.Devices.Results {
				if result.Request == screenRequest {
					playing, _ = o.screenLookup().screenOfDevice(result)
				}
			}
		}
	}
	found, resolved := playing, playing.monitor != ""
	current := &ControlScreen{}
	if !resolved {
		found, resolved = o.matchedScreen(p)
	} else {
		current.PlayClaim = namespacedKey(ns, claimName(play.Name))
		o.lastScreens[playerKey(ns, p.Metadata.Name)] = lastScreen{screen: playing, uid: p.Metadata.UID}
	}
	if !resolved {
		return nil
	}
	if allocated && idle == found {
		current.IdleClaim = namespacedKey(ns, idleClaimName(p.Metadata.Name))
	}
	current.Node, current.Monitor = found.node, found.monitor
	return current
}

func (o *operator) playerReport(p *Player, plays []Play, desired *PlayerStatus, old *PlayerReport) PlayerReport {
	play := newestControlPlay(p, plays)
	report := PlayerReport{UID: p.Metadata.UID, Generation: p.Metadata.Generation, Power: specPower(p), Active: play != nil, Play: play,
		Screen: o.controlScreen(p, play), Sinks: desired.Sinks}
	if report.Power == playerPowerOn {
		desire := o.panels.desireFor(playerKey(p.Metadata.Namespace, p.Metadata.Name), desired.PoweredOnAt)
		report.Awake = desire != panelDesireOff
		if desire == "" && old != nil && old.UID == report.UID && old.Power == playerPowerOn {
			report.Awake = old.Awake
		}
	}
	return report
}
