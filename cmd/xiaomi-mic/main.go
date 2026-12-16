package main

import (
	"log"
	"time"

	"github.com/egoist/mygo"

	"xiaomi-mic/internal/core"
	appUI "xiaomi-mic/internal/ui"
)

var appVersion = "0.2.0"

func main() {
	mygo.App.SetName("XiaomiMic")
	mygo.App.SetVersion(appVersion)
	mygo.App.SetLanguages("en", "zh-Hans")
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})

	ctrl := core.NewControllerWithDeps("", core.Deps{
		AppVersion:    appVersion,
		OnRequestQuit: mygo.App.Quit,
	})
	ui := appUI.NewAppUI(ctrl)

	var (
		releaseKeepRunning func()
		offSuspend         func()
		offResume          func()
	)

	mygo.App.WhenReady(func() {
		releaseKeepRunning = mygo.Power.KeepRunning("XiaomiMic BLE remote & audio bridge")
		offSuspend = mygo.Power.OnSuspend(ctrl.HandleSystemSuspend)
		offResume = mygo.Power.OnResume(ctrl.HandleSystemResume)

		if err := ctrl.Start(); err != nil {
			log.Printf("controller start error: %v", err)
		}
		if err := ui.Attach(); err != nil {
			log.Fatal("tray attach: ", err)
		}
		time.AfterFunc(5*time.Second, func() {
			ctrl.CheckForUpdates(true)
		})
	})

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		ctrl.CancelPermissionGuide()
	})

	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		ui.Destroy()
		if offSuspend != nil {
			offSuspend()
		}
		if offResume != nil {
			offResume()
		}
		if releaseKeepRunning != nil {
			releaseKeepRunning()
		}
		if err := ctrl.Close(); err != nil {
			log.Printf("controller close warning: %v", err)
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
