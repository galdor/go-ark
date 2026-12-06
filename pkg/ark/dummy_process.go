package ark

type DummyProcess struct {
	Process *Process
}

func NewDummyProcess() *DummyProcess {
	return &DummyProcess{}
}

func (d *DummyProcess) Start(p *Process) error {
	d.Process = p
	return nil
}

func (d *DummyProcess) Stop() {
}

func (d *DummyProcess) Main() error {
	<-d.Process.Stopping()
	return nil
}
