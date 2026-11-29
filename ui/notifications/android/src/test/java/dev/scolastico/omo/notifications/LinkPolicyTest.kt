package dev.scolastico.omo.notifications

import org.junit.Assert.*
import org.junit.Test

class LinkPolicyTest {
    private fun policy(vararg hosts:String)=LinkPolicy("http://127.0.0.1:8090/",hosts.toList())
    @Test fun omo_pages_open_inside_and_foreign_hosts_do_not() {
        val p=policy()
        listOf("http://127.0.0.1:8090/","http://127.0.0.1:8090/proxy/a/","about:blank").forEach {assertTrue(it,p.opensInside(it))}
        listOf("https://example.com/","http://127.0.0.2:8090/","http://127.0.0.1:9999/","http://127.0.0.1:5173/","http://127.0.0.1/","http://127.0.0.1.evil.example/","https://github.com/x","http://[::1]:8090/","https://good.example\\@127.0.0.1/").forEach {assertFalse(it,p.opensInside(it))}
    }
    @Test fun only_web_addresses_open_inside_even_with_a_catch_all_entry() {
        val p=policy("*")
        listOf("file:///etc/passwd","javascript:alert(1)","omo-ui:configure","data:text/html,hi","ftp://a.example/").forEach {assertFalse(it,p.opensInside(it))}
    }
    @Test fun the_setup_host_is_never_inside() {
        val p=LinkPolicy("http://localhost:8090/",listOf("*.localhost"))
        assertFalse(p.opensInside("http://tauri.localhost/"))
        assertTrue(p.opensInside("http://abc.apps.localhost:8090/"))
    }
    @Test fun subdomains_of_the_board_host_and_added_wildcards_open_inside() {
        val board=LinkPolicy("https://omo.example.com/",listOf("docs.example.com","*.corp.example","wiki.*"))
        assertTrue(board.opensInside("https://abc.omo.example.com/"))
        assertFalse(board.opensInside("https://xomo.example.com/"))
        assertTrue(board.opensInside("https://DOCS.example.com:8080/a"))
        assertTrue(board.opensInside("https://a.b.corp.example/"))
        assertTrue(board.opensInside("https://wiki.local/"))
        assertFalse(board.opensInside("https://corp.example/"))
        assertFalse(board.opensInside("https://docs.example.com.evil.net/"))
    }
    @Test fun the_board_host_matches_only_on_the_boards_port_also_for_subdomains() {
        val local=LinkPolicy("http://localhost:8090/",emptyList())
        assertTrue(local.opensInside("http://localhost:8090/proxy/a/"))
        assertFalse(local.opensInside("http://localhost:5173/"))
        assertFalse(local.opensInside("http://localhost/"))
        assertTrue(local.opensInside("http://a.localhost:8090/"))
        assertFalse(local.opensInside("http://a.localhost:5173/"))
        val public=LinkPolicy("https://omo.example.com/",emptyList())
        assertTrue(public.opensInside("https://omo.example.com:443/x"))
        assertTrue(public.opensInside("https://abc.omo.example.com/"))
        assertFalse(public.opensInside("https://omo.example.com:8443/"))
        assertFalse(public.opensInside("http://omo.example.com/"))
        assertTrue(LinkPolicy("http://127.0.0.1:8090/",listOf("localhost")).opensInside("http://localhost:5173/"))
    }
    @Test fun outside_targets_are_web_addresses_without_credentials() {
        assertEquals("https://example.com/a?b#c",LinkPolicy.outsideTarget("https://example.com/a?b#c"))
        listOf("file:///etc/passwd","javascript:alert(1)","omo-ui:configure","about:blank","mailto:a@b.c","https://u:p@example.com/").forEach {assertNull(it,LinkPolicy.outsideTarget(it))}
    }
    @Test fun the_relays_virtual_address_maps_onto_the_private_board_address() {
        val p=LinkPolicy("http://127.0.0.1:8090/",emptyList())
        assertEquals("http://127.0.0.1:8090/_omo/proxy/bootstrap#grant",p.localize("http://omo-relay.invalid/_omo/proxy/bootstrap#grant"))
        assertEquals("http://127.0.0.1:8090/proxy/ab/x?q=1",p.localize("http://OMO-relay.invalid:80/proxy/ab/x?q=1"))
        assertEquals("http://127.0.0.1:8090/",p.localize("http://omo-relay.invalid"))
        assertTrue(p.opensInside(p.localize("http://omo-relay.invalid/proxy/ab/")!!))
        listOf("http://127.0.0.1:8090/","https://omo-relay.invalid/","http://x.omo-relay.invalid/","http://omo-relay.invalid.evil.example/","https://example.com/","javascript:alert(1)","http://u:p@omo-relay.invalid/").forEach {assertNull(it,p.localize(it))}
    }
    @Test fun registered_apps_at_their_tunnel_address_open_inside_and_nothing_like_it_does() {
        val p=policy()
        val id="0123456789abcdef0123456789abcdef"
        listOf("http://my-app-$id.omo/","http://app-$id.omo:80/start?q=a%20b","http://APP-$id.omo/x").forEach {assertTrue(it,p.opensInside(it));assertTrue(it,LinkPolicy.isApp(it))}
        listOf("https://app-$id.omo/","http://app-$id.omo:8080/","http://app-$id.omo.example/","http://$id.omo/","http://app-0123456789abcdef0123456789abcde.omo/","http://app-0123456789ABCDEF0123456789abcdef.omo/","http://a_b-$id.omo/","http://u:p@app-$id.omo/","http://omo/").forEach {assertFalse(it,p.opensInside(it));assertFalse(it,LinkPolicy.isApp(it))}
    }
}
