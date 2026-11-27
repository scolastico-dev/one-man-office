package dev.scolastico.omo.notifications

import android.app.Activity
import android.graphics.Color
import android.view.View
import android.view.ViewGroup
import android.webkit.WebView
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat

/** App-owned frame outside both documents. Only native view switching sets trust. */
class TrustedChrome(private val activity:Activity, private val setup:WebView) {
    val frame=LinearLayout(activity)
    val caption=TextView(activity)
    val connection=Button(activity)
    private var board:WebView?=null
    private var navigate:(String)->Unit={}
    private var browserHidden=true
    private val browser=BrowserControls(activity) {action,url ->
        when(action) {
            "back" -> board?.goBack()
            "forward" -> board?.goForward()
            "reload" -> board?.reload()
            "navigate" -> navigate(url)
        }
    }
    init {
        val parent=setup.parent as ViewGroup
        val index=parent.indexOfChild(setup)
        val layout=setup.layoutParams
        parent.removeView(setup)
        frame.orientation=LinearLayout.VERTICAL
        val padding=(4*activity.resources.displayMetrics.density).toInt()
        // Both documents and the native caption share one safe viewport. Consume
        // these insets here so WebView does not apply the same safe area again.
        ViewCompat.setOnApplyWindowInsetsListener(frame) { view,insets ->
            val safe=insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout())
            view.setPadding(safe.left,safe.top,safe.right,safe.bottom)
            WindowInsetsCompat.CONSUMED
        }
        val header=LinearLayout(activity)
        caption.setTextColor(Color.WHITE)
        caption.setPadding(padding*2,padding*2,padding*2,padding*2)
        header.addView(caption,LinearLayout.LayoutParams(0,ViewGroup.LayoutParams.WRAP_CONTENT,1f))
        connection.text="Connection"
        connection.setOnClickListener {showSetup()}
        header.addView(connection)
        frame.addView(header)
        frame.addView(browser)
        frame.addView(setup,LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,0,1f))
        parent.addView(frame,index,layout)
        ViewCompat.requestApplyInsets(frame)
        showSetup()
    }
    fun showBoard(view:WebView) {
        board?.let { if(it!==view) {frame.removeView(it);it.destroy()} }
        board=view
        if(view.parent==null) frame.addView(view,LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,0,1f))
        setup.visibility=View.GONE
        view.visibility=View.VISIBLE
        caption.text="omo ui · Host content"
        frame.setBackgroundColor(Color.rgb(83,49,26))
        activity.title=caption.text
        browser.visibility=if(browserHidden) View.GONE else View.VISIBLE
    }
    fun showSetup() {
        board?.visibility=View.GONE
        browser.visibility=View.GONE
        setup.visibility=View.VISIBLE
        caption.text="omo ui · Trusted Connection"
        frame.setBackgroundColor(Color.rgb(29,66,128))
        activity.title=caption.text
    }
    fun updateBrowser(url:String,hidden:Boolean,onNavigate:(String)->Unit) {
        browserHidden=hidden
        navigate=onNavigate
        browser.update(url,hidden || setup.visibility==View.VISIBLE)
    }
    fun closeBoard() {
        board?.let {frame.removeView(it);it.stopLoading();it.destroy()}
        board=null
        browserHidden=true
        showSetup()
    }
}
