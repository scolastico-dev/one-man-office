package dev.scolastico.omo.notifications

import android.app.Service
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.Bundle
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.Message
import android.os.Messenger

/** Main-process callbacks are removed before delivery, so stale/dead generations cannot retire new listeners. */
internal object ProxyBrowserOwners {
    private val callbacks=mutableMapOf<String,()->Unit>()
    @Synchronized fun watch(id:String,closed:()->Unit) {callbacks[id]=closed}
    @Synchronized fun cancel(id:String) {callbacks.remove(id)}
    fun retire(id:String) {val closed=synchronized(this) {callbacks.remove(id)};closed?.invoke()}
    @Synchronized fun contains(id:String)=callbacks.containsKey(id)
}

/** A foreground browser binds this main-process service to keep its Rust listener owner important. */
class ProxyBrowserOwnerService:Service() {
    private data class Registration(val binder:IBinder,val death:IBinder.DeathRecipient)
    private val browsers=mutableMapOf<String,Registration>()
    private val main=Handler(Looper.getMainLooper())
    private val messenger=Messenger(Handler(Looper.getMainLooper()) {message ->
        val id=message.data.getString("id")
        val binder=message.replyTo?.binder
        if(message.what==1 && id!=null && binder!=null && ProxyBrowserOwners.contains(id)) {
            forget(id)
            val death=IBinder.DeathRecipient {main.post {retire(id)}}
            browsers[id]=Registration(binder,death)
            try {binder.linkToDeath(death,0)} catch(_:android.os.RemoteException) {retire(id)}
        }
        true
    })
    override fun onBind(intent:Intent):IBinder=messenger.binder
    private fun forget(id:String) {
        browsers.remove(id)?.let {registration ->
            try {registration.binder.unlinkToDeath(registration.death,0)} catch(_:java.util.NoSuchElementException) {}
        }
    }
    private fun retire(id:String) {forget(id);ProxyBrowserOwners.retire(id)}
    override fun onUnbind(intent:Intent):Boolean {
        for(id in browsers.keys.toList()) retire(id)
        return false
    }
    override fun onDestroy() {
        for(id in browsers.keys.toList()) retire(id)
        super.onDestroy()
    }
}

/** No automatic reconnect: owner death closes the browser instead of reusing a dead proxy port. */
internal class ProxyBrowserOwnerConnection(
    private val context:Context,private val id:String,
    private val ready:()->Unit,private val lost:()->Unit,
):ServiceConnection {
    private var bound=false
    private var closed=false
    private val liveness=Messenger(Handler(Looper.getMainLooper()) {true})
    fun start() {
        if(closed) return
        bound=true
        try {
            bound=context.bindService(Intent(context,ProxyBrowserOwnerService::class.java),this,Context.BIND_AUTO_CREATE or Context.BIND_IMPORTANT)
        } catch(_:Exception) {bound=false}
        if(!bound) failed()
    }
    override fun onServiceConnected(name:ComponentName,binder:IBinder) {
        if(closed) return
        try {
            Messenger(binder).send(Message.obtain().apply {
                what=1;data=Bundle().apply {putString("id",id)};replyTo=liveness
            })
            ready()
        } catch(_:android.os.RemoteException) {failed()}
    }
    override fun onServiceDisconnected(name:ComponentName) {failed()}
    override fun onBindingDied(name:ComponentName) {failed()}
    override fun onNullBinding(name:ComponentName) {failed()}
    private fun failed() {if(!closed) {close();lost()}}
    fun close() {
        if(closed) return
        closed=true
        if(bound) {
            bound=false
            try {context.unbindService(this)} catch(_:IllegalArgumentException) {}
        }
    }
}
