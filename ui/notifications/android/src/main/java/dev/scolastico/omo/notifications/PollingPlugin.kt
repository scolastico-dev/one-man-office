package dev.scolastico.omo.notifications

import android.app.Activity
import android.content.Intent
import android.webkit.WebView
import androidx.webkit.ScriptHandler
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import app.tauri.annotation.Command
import app.tauri.annotation.InvokeArg
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Channel
import app.tauri.plugin.Invoke
import app.tauri.plugin.JSObject
import app.tauri.plugin.Plugin
import java.util.concurrent.Executors
import org.json.JSONObject

@InvokeArg class ActivationArgs {lateinit var handler:Channel}
@TauriPlugin
class PollingPlugin(private val activity:Activity):Plugin(activity) {
    private val io=Executors.newSingleThreadExecutor()
    private var webView:WebView?=null
    private var bridge:ScriptHandler?=null
    private var chrome:TrustedChrome?=null
    private var board:RemoteBoard?=null
    private var activation:Channel?=null
    private var browserClosed:Channel?=null
    private var pending:Intent?=null
    override fun load(webView:WebView) {
        this.webView=webView
        chrome=TrustedChrome(activity,webView)
        val owner=activity as androidx.activity.ComponentActivity
        owner.onBackPressedDispatcher.addCallback(owner,object:androidx.activity.OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                val remote=board?.view
                if(remote?.visibility==android.view.View.VISIBLE) {
                    if(remote.canGoBack()) remote.goBack() else chrome?.showSetup()
                } else {
                    isEnabled=false
                    owner.onBackPressedDispatcher.onBackPressed()
                    isEnabled=true
                }
            }
        })
        Channels.create(activity)
        pending=activity.intent
        dispatch()
    }
    override fun onNewIntent(intent:Intent) {pending=intent;dispatch()}
    private fun dispatch() {
        val channel=activation ?: return
        val intent=pending ?: return
        pending=null
        io.execute {
            try {RuntimePolling.engine(activity).activation(intent)?.let {channel.send(JSObject(it.toString()))}}
            catch(e:Exception) {/* No credentials, stale work or invalid launch: stay on setup. */}
        }
    }
    private fun async(invoke:Invoke, action:(PollingEngine)->JSONObject) {
        io.execute {
            try {invoke.resolve(JSObject(action(RuntimePolling.engine(activity)).toString()))}
            catch(e:Exception) {invoke.reject("Android notification operation failed. Check permissions, saved credentials and notification channels in Android Settings.")}
        }
    }
    @Command fun configure(invoke:Invoke) {
        val args=JSONObject(invoke.getArgs().toString())
        async(invoke) {it.configure(args);it.status()}
    }
    @Command fun disconnect(invoke:Invoke) {
        bridge?.remove();bridge=null
        board?.close();board=null
        chrome?.closeBoard()
        async(invoke) {it.configure(null);it.status()}
    }
    @Command fun status(invoke:Invoke) = async(invoke) {it.status().put("proxy_browser_supported",ProxyBrowserActivity.supported(activity))}
    @Command fun recover(invoke:Invoke) {
        val replay=invoke.getArgs().getBoolean("replay")
        async(invoke) {it.recover(replay);it.status()}
    }
    @Command fun registerActivation(invoke:Invoke) {
        activation=invoke.parseArgs(ActivationArgs::class.java).handler
        dispatch()
        invoke.resolve()
    }
    @Command fun closeBoard(invoke:Invoke) {
        AppProxy.clear(io)
        board?.close();board=null
        chrome?.closeBoard()
        invoke.resolve()
    }
    @Command fun showConnection(invoke:Invoke) {
        chrome?.showSetup()
        invoke.resolve()
    }
    @Command fun openSignIn(invoke:Invoke) {
        try {SignInBrowser.open(activity,invoke.getArgs().getString("url"));invoke.resolve()}
        catch(e:Exception) {invoke.reject("Cannot open the system sign-in browser.")}
    }
    @Command fun openBoard(invoke:Invoke) {
        val frame=chrome ?: return invoke.reject("Native connection frame is unavailable.")
        try {
            board?.close();board=null
            frame.closeBoard()
            board=RemoteBoard(activity,frame,JSONObject(invoke.getArgs().toString()))
            invoke.resolve()
        } catch(e:Exception) {
            invoke.reject("Cannot open the board. Update Android System WebView.")
        }
    }
    @Command fun registerProxyBrowser(invoke:Invoke) {
        browserClosed=invoke.parseArgs(ActivationArgs::class.java).handler
        invoke.resolve()
    }
    @Command fun openProxyBrowser(invoke:Invoke) {
        val args=invoke.getArgs()
        val id=args.getString("id")
        val port=args.optInt("port",0)
        val url=args.getString("url")
        if(!ProxyBrowserActivity.supported(activity) || port !in 1..65535 || LinkPolicy.outsideTarget(url)==null || browserClosed==null) {
            invoke.reject("Update Android System WebView for isolated proxy browser support.");return
        }
        ProxyBrowserOwners.watch(id) {browserClosed?.send(JSObject().put("id",id))}
        val receiver=object:android.os.ResultReceiver(android.os.Handler(android.os.Looper.getMainLooper())) {
            override fun onReceiveResult(code:Int,data:android.os.Bundle?) {
                if(data?.getString("id")==id) ProxyBrowserOwners.retire(id)
            }
        }
        try {
            activity.startActivity(Intent(activity,ProxyBrowserActivity::class.java)
                .putExtra("id",id).putExtra("port",port).putExtra("url",url).putExtra("closed",receiver))
            invoke.resolve()
        } catch(_:Exception) {ProxyBrowserOwners.cancel(id);invoke.reject("Cannot open proxy browser.")}
    }
    @Command fun closeProxyBrowser(invoke:Invoke) {
        ProxyBrowserOwners.cancel(invoke.getArgs().getString("id"))
        activity.sendBroadcast(Intent(ProxyBrowserActivity.CLOSE).setPackage(activity.packageName)
            .putExtra("id",invoke.getArgs().getString("id")))
        invoke.resolve()
    }
    @Command fun setForwardProxy(invoke:Invoke) {
        val port=invoke.getArgs().optInt("port",0)
        if(port !in 1..65535) return invoke.reject("Invalid app proxy port.")
        AppProxy.apply(port,io) {ok -> if(ok) invoke.resolve() else invoke.reject("This Android System WebView cannot route omo's apps. Update it.")}
    }
    @Command fun setLinkHosts(invoke:Invoke) {
        val list=invoke.getArgs().getJSONArray("hosts")
        board?.setHosts(List(list.length()) {list.getString(it)})
        invoke.resolve()
    }
    @Command fun navigateBoard(invoke:Invoke) {
        try {board?.navigate(invoke.getArgs().getString("url"));invoke.resolve()}
        catch(e:Exception) {invoke.reject("Cannot navigate the board.")}
    }
    @Command fun setBridge(invoke:Invoke) {
        val view=webView ?: return invoke.reject("Board WebView is unavailable.")
        if(!WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
            invoke.reject("Update Android System WebView to support native board notifications.");return
        }
        val args=invoke.getArgs()
        bridge?.remove()
        bridge=WebViewCompat.addDocumentStartJavaScript(view,args.getString("script"),setOf(args.getString("origin")))
        invoke.resolve()
    }
}
