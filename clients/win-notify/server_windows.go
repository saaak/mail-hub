package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"time"

	"mailhub/win-notify/internal/core"
)

// startServer listens for LAN pushes from mail-hub. The listener is bound to
// all interfaces so the NAS can reach this machine over the local network.
func (a *application) startServer(gen uint64, cfg core.Config, notify bool) {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		detail := fmt.Sprintf("端口 %d 无法监听（可能被占用）：%v", cfg.Port, err)
		a.logf("启动推送监听失败：%v", err)
		a.setStatus(gen, "监听失败", detail)
		if notify {
			a.enqueueToast(toastRequest{
				Title: "mail-hub 通知未能监听",
				Body:  detail + "\n右键托盘图标 → 设置… 更换端口。",
			})
		}
		return
	}

	handler := &core.NotifyHandler{
		Token:    cfg.Token,
		OnNotice: func(n core.Notice) { a.handleNotice(gen, n) },
	}
	mux := http.NewServeMux()
	mux.Handle("/notify", handler)
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, `{"ok":true,"app":"mail-hub notify"}`)
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	ctx, cancel := context.WithCancel(a.ctx)
	if !a.installListener(gen, ln, cancel) {
		_ = ln.Close()
		return
	}
	a.setStatus(gen, "监听中", lanURLs(cfg.Port)[0])
	a.logf("推送监听已启动：端口 %d", cfg.Port)

	go func() {
		defer cancel()
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			a.logf("推送监听中断：%v", err)
			a.setStatus(gen, "监听中断", err.Error())
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutdownCancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
}

// lanURLs returns the addresses the NAS can use to reach this machine, with
// common home-LAN ranges first and loopback only as a last resort.
func lanURLs(port int) []string {
	type candidate struct {
		url  string
		rank int
	}
	var list []candidate
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			rank := 9
			switch {
			case ip[0] == 192 && ip[1] == 168:
				rank = 0
			case ip[0] == 10:
				rank = 1
			case ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31:
				rank = 2
			}
			list = append(list, candidate{
				url:  fmt.Sprintf("http://%s:%d", ip.String(), port),
				rank: rank,
			})
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].rank != list[j].rank {
			return list[i].rank < list[j].rank
		}
		return list[i].url < list[j].url
	})
	urls := make([]string, 0, len(list))
	for _, c := range list {
		urls = append(urls, c.url)
	}
	if len(urls) == 0 {
		urls = append(urls, fmt.Sprintf("http://127.0.0.1:%d", port))
	}
	return urls
}
