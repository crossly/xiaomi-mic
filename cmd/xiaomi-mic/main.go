package main

import (
	"log"
	"time"

	"github.com/egoist/mygo"

	"xiaomi-mic/internal/core"
	appUI "xiaomi-mic/internal/ui"
)

var appVersion = "0.1.2"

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

	mygo.App.WhenReady(func() {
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
		if err := ctrl.Close(); err != nil {
			log.Printf("controller close warning: %v", err)
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
