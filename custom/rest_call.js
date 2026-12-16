 // Example of Http request callable from js  
 //
 // data = httpCall( method, url, token, body ) 
 //
 // set at return the variables  Set_Cookies,  Status  into  javascript
 //
 // Content-Type will be json if data starts by { or [ 
 //        else will be formdata  on  POST
 //        else text ( default )
 //
 // The url can be treat by Proxy itself, follows redirections, but no execjs ( no recursive js )
 //

function execjs()
{  
   ////println( "httpCall : GET " , Frontend_URL )
 
   // Use frontend url, or backend url , all in values ( see in_out.js ) 
   const json = httpCall("GET", Frontend_URL, "VARUcfBRltaH14PmwdVZ_AMd-87TLQqz", "body", {"toto":"tutu"}) 

   // Recupération from httpCall
   const code = Status          // int : http response status
   ////println( "The Status : " , code )
   ////println( "The body length : " , json.length )

   // ajout d'un cookie (plusieurs : separateur ", ")
   cookie = "MyCook=value; Path=/mantis; Max-Age=0; HttpOnly; Secure;"  
   
   return { Data: json, Code : code, Set_Cookies : cookie }
   // ou return json : données seules   
   // ou return code entier du status, sans données 
   // ou Objet avec  Data, Code, Setc
}

// Return to go
execjs()