package vm

                                                                            
                                                                             
                                                                      
func activityObservationEnabled(sv StateView) bool {
	if v, ok := sv.(interface{ ActivityObservationEnabled() bool }); ok {
		return v.ActivityObservationEnabled()
	}
	return true
}

func (s *overlayStateView) BindActivityObservation(enabled bool) {
	s.activityObservationBound, s.activityObservation = true, enabled
}
func (s *overlayStateView) ActivityObservationEnabled() bool {
	return !s.activityObservationBound || s.activityObservation
}

                                                                            
                                                                         
func (x *Executor) SetExplorerObserver(enabled bool) {
	x.explorerObserver, x.explorerObserverBound = enabled, true
}

                                                                          
                                                                
func (x *Executor) ExplorerObserverEnabled() bool { return x != nil && x.explorerObserver }
