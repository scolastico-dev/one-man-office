//! Connection protocol shared by the desktop shell and mobile scheduling adapters.
pub mod client;
pub mod config;
pub mod delivery;
mod saved;
pub use client::*;
pub use config::*;
pub use delivery::*;
pub use saved::*;
pub type Result<T> = std::result::Result<T, String>;

pub mod lifecycle;
pub mod links;

pub mod local;
pub use local::*;

mod chrome;
pub mod relay;
pub use chrome::{
    BrowserOpen, FocusWindows, browser_controls_visible, browser_open_request, host_window_title,
    is_close_request, trusted_setup_document,
};
pub mod tunnel;
pub use tunnel::*;

pub mod forwards;
pub use forwards::*;
mod forward_listener;
pub use forward_listener::*;

pub mod ports;
pub use ports::*;

pub mod device;
pub use device::*;

mod device_terminal;
