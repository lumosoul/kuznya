package probe

// New возвращает доступ к железу этого компьютера.
func New() Prober { return newDarwinProbe(runCommand) }
