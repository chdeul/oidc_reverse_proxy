 // Example of  Http request transformation from js  
 //
 
function execjs()
{
    // backend Auto login mantis ( from sso in reality )
    Remote_User = "administrator"  // from proxy and sso
    password = "chdeul"            // const password in to mantis base

    // On Get login_page.php Mantis ==>  rewrite to Post login.php, with form-data to authenticate 
    if ( Remote_User !== "admin" && Method === "GET" && !Query_String ) {

        ////println( "  Autologin mantis " )

        // Use frontend url to get login page, or backend url  
        let page = httpCall(Method, Frontend_URL, "", "") 

        ////println( "  login_page : " , Status )
        if ( Status != 200 ) {
            return Status 
        }
        // Find into login page the hidden request id  ( csrf security )
        let pos = page.indexOf('<input type="hidden" name="login_token" value="');
        let fin = page.indexOf('"',pos+47)
        let reqid = page.substring(pos+47,fin);

        ////println( "  login_token A : " , reqid )

        // Cookie PHPSESSIONID has been set
        ////println( "  Cookie : " , Cookie )

        let  fdata = "form-data&return=index.php&login_token=" + reqid + "&username=" + Remote_User 
       
        // Use frontend url to get login page, or backend url  
        page = httpCall("POST", Frontend_URL.replace("login_page","login_password_page"), "", fdata) 

        ////println( "  login_password_page : " , Status )
        if ( Status != 200 ) {
            return Status 
        }
        // Find into login page the hidden request id  ( csrf security )
        pos = page.indexOf('<input type="hidden" name="login_token" value="');
        fin = page.indexOf('"',pos+47)
        reqid = page.substring(pos+47,fin);

        ////println( "  login_token B : " , reqid )
 
        // Create formdata to automate authentication                                                  
        fdata = "return=index.php&login_token=" + reqid + "&username=" + Remote_User + "&password=" + password + "&perm_login=on"
        return ({     
            "Method": "POST",
            "Url":  Frontend_URL.replace("_page",""),
            "Content-Type": "application/x-www-form-urlencoded",        
            "Body": fdata,
            "Set-Cookies": "mon_cook=test; Path=/; HttpOnly; Secure, ton_cook=test2; Path=/mantis; HttpOnly; Max-Age=0; Secure; SameSite=Lax",  
            // Content-length : automatique
        })
    } else  {
        // Normal proxified request
        // Login page for Admin or error login page ... 
        return ({ })     
    }
}

// Return to go
execjs()