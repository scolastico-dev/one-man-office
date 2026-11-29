package dev.scolastico.omo.notifications

import android.content.Context
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout

/** Browser actions stay in native chrome, outside the remote document. */
class BrowserControls(context:Context, private val action:(String,String)->Unit):LinearLayout(context) {
    val back=Button(context)
    val forward=Button(context)
    val reload=Button(context)
    val address=EditText(context)
    val go=Button(context)
    init {
        orientation=HORIZONTAL
        fun button(view:Button,label:String,command:String) {
            view.text=label;view.contentDescription=command.replaceFirstChar {it.uppercase()}
            view.minWidth=0;view.minimumWidth=0
            view.setOnClickListener {action(command,"")}
            addView(view,LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT,ViewGroup.LayoutParams.WRAP_CONTENT))
        }
        button(back,"←","back");button(forward,"→","forward");button(reload,"↻","reload")
        address.contentDescription="Address"
        address.setSingleLine(true)
        address.inputType=android.text.InputType.TYPE_CLASS_TEXT or android.text.InputType.TYPE_TEXT_VARIATION_URI
        address.imeOptions=EditorInfo.IME_ACTION_GO
        address.setOnEditorActionListener {_,id,_ -> if(id==EditorInfo.IME_ACTION_GO) {action("navigate",address.text.toString().trim());true} else false}
        addView(address,LayoutParams(0,ViewGroup.LayoutParams.WRAP_CONTENT,1f))
        go.text="Go";go.minWidth=0;go.minimumWidth=0
        go.setOnClickListener {action("navigate",address.text.toString().trim())}
        addView(go)
        visibility=View.GONE
    }
    fun update(url:String,hidden:Boolean) {
        if(!address.hasFocus()) address.setText(url)
        visibility=if(hidden) View.GONE else View.VISIBLE
    }
}

internal data class BrowserPageRequest(val url:String,val hidden:Boolean,val tunnel:String?=null)
internal fun parseBrowserOpen(url:String):BrowserPageRequest? {
    if(!url.startsWith("omo-ui:open?")) return null
    val query=android.net.Uri.parse("https://native.invalid/?"+url.substringAfter('?'))
    if(query.queryParameterNames.any {it !in listOf("url","hide_browser_controls","tunnel","focus_key")}) return null
    if(query.getQueryParameters("url").size!=1 || query.getQueryParameters("hide_browser_controls").size>1 || query.getQueryParameters("tunnel").size>1 || query.getQueryParameters("focus_key").size>1) return null
    val target=query.getQueryParameter("url") ?: return null
    val hidden=query.getQueryParameter("hide_browser_controls") ?: "false"
    if(LinkPolicy.outsideTarget(target)==null || hidden !in listOf("true","false")) return null
    val tunnel=query.getQueryParameter("tunnel")
    if(tunnel!=null && !LinkPolicy.isApp(tunnel)) return null
    return BrowserPageRequest(target,hidden=="true",tunnel)
}
