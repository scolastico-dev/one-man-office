//! Desktop window policy; ownership is established by the native local runtime,
//! never by the configured connection mode.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CloseIntent {
    Main,
    LastSetup,
    ConnectedSetup,
    Child,
    Quit,
}
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CloseAction {
    CloseWindow,
    Hide,
    Exit,
    StopAndExit,
}
/// `no_tray` is the setting that makes the window's close really end the app;
/// by default the main and the last setup window hide to the tray, whoever started the server.
pub fn close_action(intent: CloseIntent, owned_live: bool, no_tray: bool) -> CloseAction {
    match intent {
        CloseIntent::ConnectedSetup | CloseIntent::Child => CloseAction::CloseWindow,
        CloseIntent::Quit => exit_action(owned_live),
        CloseIntent::Main | CloseIntent::LastSetup if no_tray => exit_action(owned_live),
        CloseIntent::Main | CloseIntent::LastSetup => CloseAction::Hide,
    }
}
fn exit_action(owned_live: bool) -> CloseAction {
    if owned_live {
        CloseAction::StopAndExit
    } else {
        CloseAction::Exit
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn main_and_last_setup_close_hide_to_the_tray_by_default_owned_or_not() {
        for intent in [CloseIntent::Main, CloseIntent::LastSetup] {
            for owned in [false, true] {
                assert_eq!(close_action(intent, owned, false), CloseAction::Hide);
            }
        }
    }
    #[test]
    fn without_tray_closing_ends_the_app_and_stops_only_an_owned_server() {
        for intent in [CloseIntent::Main, CloseIntent::LastSetup] {
            assert_eq!(close_action(intent, false, true), CloseAction::Exit);
            assert_eq!(close_action(intent, true, true), CloseAction::StopAndExit);
        }
    }
    #[test]
    fn closing_connection_or_child_keeps_the_connected_board_running() {
        for intent in [CloseIntent::ConnectedSetup, CloseIntent::Child] {
            for owned in [false, true] {
                for setting in [false, true] {
                    assert_eq!(
                        close_action(intent, owned, setting),
                        CloseAction::CloseWindow
                    );
                }
            }
        }
    }
    #[test]
    fn explicit_quit_exits_and_stops_only_an_owned_server() {
        for setting in [false, true] {
            assert_eq!(
                close_action(CloseIntent::Quit, false, setting),
                CloseAction::Exit
            );
            assert_eq!(
                close_action(CloseIntent::Quit, true, setting),
                CloseAction::StopAndExit
            );
        }
    }
}
