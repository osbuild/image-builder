package manifest

func (br *BuildrootFromContainer) Dependents() []Pipeline {
	return br.dependents
}
