package window

import "os"

// terminate завершает браузер. К этому времени его окна уже закрыты, а
// профиль служебный, терять в нём нечего.
func terminate(p *os.Process) { _ = p.Kill() }

// В Windows браузер выходит вместе с последним окном, искать его незачем.
func owner(string) *os.Process { return nil }
