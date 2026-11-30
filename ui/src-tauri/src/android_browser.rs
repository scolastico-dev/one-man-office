//! Android's browser WebView runs in its own process; only SOCKS bytes cross back.
use omo_ui_core::{ForwardConnector, ForwardListener, Result};
use tauri::{AppHandle, Manager};

pub struct Resources {
    id: String,
    listener: ForwardListener,
}

pub fn open(app: &AppHandle, address: &str) -> Result<serde_json::Value> {
    let target = omo_ui_core::links::browser_address(address)?;
    let state = app.state::<crate::Shell>();
    let mut session = state
        .session
        .lock()
        .map_err(|_| "Connection state is unavailable.")?;
    let c = session.active.as_mut().ok_or("Connect to omo first.")?;
    if !c.browser_tunnel {
        return Err("This server does not support the proxy browser.".into());
    }
    // A new generation prevents a closing Activity's callback from retiring a later browser.
    close(app, c)?;
    let connector = ForwardConnector::new(&c.client.config, &c.secret)?;
    c.browser = Some(Resources {
        id: omo_ui_core::Config::new_id(),
        listener: tauri::async_runtime::block_on(ForwardListener::browser(connector))?,
    });
    let browser = c.browser.as_ref().expect("browser listener");
    let result = crate::android_worker(app).call::<serde_json::Value>(
        "openProxyBrowser",
        serde_json::json!({
            "id":browser.id,"port":browser.listener.address().port(),"url":target.as_str(),
        }),
    );
    if let Err(error) = result {
        close(app, c)?;
        return Err(error);
    }
    Ok(serde_json::json!([]))
}

pub fn close(app: &AppHandle, connection: &mut crate::Connection) -> Result<()> {
    if let Some(browser) = connection.browser.take() {
        let closed = crate::android_worker(app)
            .call::<serde_json::Value>("closeProxyBrowser", serde_json::json!({"id":browser.id}));
        let stopped = tauri::async_runtime::block_on(browser.listener.stop());
        stopped?;
        closed?;
    }
    Ok(())
}

pub fn retired(app: &AppHandle, id: &str) {
    let state = app.state::<crate::Shell>();
    let Ok(_operation) = state.operation.lock() else {
        return;
    };
    let Ok(mut session) = state.session.lock() else {
        return;
    };
    let Some(c) = session.active.as_mut() else {
        return;
    };
    if c.browser.as_ref().is_some_and(|b| b.id == id) {
        let browser = c.browser.take().expect("matching browser");
        if let Err(error) = tauri::async_runtime::block_on(browser.listener.stop()) {
            session.error = error;
        }
    }
}
