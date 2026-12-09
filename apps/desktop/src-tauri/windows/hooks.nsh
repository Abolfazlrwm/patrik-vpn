; NSIS installer hooks: install/remove the privileged PATRIK VPN service.
; The service binary (patrik-daemon.exe) and wintun.dll are shipped as
; bundle resources next to the app executable.

!macro NSIS_HOOK_POSTINSTALL
  nsExec::ExecToLog '"$INSTDIR\patrik-daemon.exe" install'
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  nsExec::ExecToLog '"$INSTDIR\patrik-daemon.exe" uninstall'
!macroend
