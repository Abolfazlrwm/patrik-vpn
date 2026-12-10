; NSIS installer hooks: install/remove the privileged PATRIK VPN service.
; The service binary (patrik-daemon.exe) and wintun.dll are shipped as
; bundle resources next to the app executable. (The MSI installs the service
; natively instead: windows/service.wxs.)

!macro NSIS_HOOK_PREINSTALL
  ; Upgrade/repair: stop the running service so patrik-daemon.exe is not
  ; locked while the installer replaces it. Harmless on a fresh install.
  nsExec::ExecToLog 'powershell.exe -NoProfile -NonInteractive -Command "Stop-Service -Name PatrikVPN -ErrorAction SilentlyContinue"'
!macroend

!macro NSIS_HOOK_POSTINSTALL
  ; Idempotent: creates the service, or re-points and restarts an existing one.
  nsExec::ExecToLog '"$INSTDIR\patrik-daemon.exe" install'
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  nsExec::ExecToLog '"$INSTDIR\patrik-daemon.exe" uninstall'
!macroend
