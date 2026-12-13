package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
)

func taskEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func taskXML(s serviceSpec, sid string) []byte {
	args := []string{"device", "-paired-dir", s.Pair, "-dc-config", s.Config}
	for i := range args {
		args[i] = syscall.EscapeArg(args[i])
	}
	return []byte(fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\"><RegistrationInfo><Description>Cloudpiercer Device</Description></RegistrationInfo><Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId></LogonTrigger></Triggers><Principals><Principal id=\"Author\"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals><Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure></Settings><Actions Context=\"Author\"><Exec><Command>%s</Command><Arguments>%s</Arguments></Exec></Actions></Task>", sid, sid, taskEscape(s.Binary), taskEscape(strings.Join(args, " "))))
}

func nativeService(ctx context.Context, action string, s serviceSpec) error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if !filepath.IsAbs(ps) {
		return errors.New("SystemRoot unavailable")
	}
	run := func(body string) error {
		return nativeRun(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; $n='"+s.Name+"'; "+body)
	}
	if action == "install" {
		if err := run("if (Get-ScheduledTask -TaskName $n -ErrorAction SilentlyContinue) { throw 'task already exists' }"); err != nil {
			return err
		}
		f, err := os.CreateTemp(s.Pair, "task-*.xml")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(taskXML(s, u.Uid))
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "schtasks.exe")
		// No /F: never overwrite another task. XML contains paths only.
		if err := nativeRun(ctx, exe, "/Create", "/TN", s.Name, "/XML", f.Name()); err != nil {
			return err
		}
		return run("Start-ScheduledTask -TaskName $n")
	}
	switch action {
	case "start":
		return run("Enable-ScheduledTask -TaskName $n | Out-Null; Start-ScheduledTask -TaskName $n")
	case "stop":
		return run("Disable-ScheduledTask -TaskName $n | Out-Null; Stop-ScheduledTask -TaskName $n")
	case "check-running":
		return run("if ((Get-ScheduledTask -TaskName $n).State -ne 'Running') { throw 'task not running' }")
	case "status":
		return run("Get-ScheduledTask -TaskName $n | Select-Object TaskName,State | Format-List; Get-ScheduledTaskInfo -TaskName $n | Select-Object LastRunTime,LastTaskResult | Format-List")
	case "uninstall":
		return run("Disable-ScheduledTask -TaskName $n | Out-Null; Stop-ScheduledTask -TaskName $n; Unregister-ScheduledTask -TaskName $n -Confirm:$false")
	}
	return errors.New("unknown service action")
}
