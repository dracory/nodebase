package function

import (
	"context"
	"fmt"
	"testing"

	nodestore "github.com/dracory/nodestore"
)

func TestProbeEulaChain(t *testing.T) {
	host := newFakeHost()
	bbcodeNode := newNode(BBCODE_SRC, host)
	genNode := newNode(GEN_SRC, host)

	in := nodestore.NewMessage().SetID("in1").SetPayload(map[string]interface{}{
		"product_title": "Test",
	}).SetMetadata(map[string]interface{}{
		"license_template": "[heading1]{PRODUCT_TITLE}[/heading1]",
		"req": map[string]interface{}{
			"query": map[string]interface{}{"cmd": "license-generate-ajax"},
			"body": map[string]interface{}{
				"product_title":          "Test",
				"product_version":        "1.0",
				"product_author_name":    "Me",
				"product_copyright_year": "2024",
				"product_country_law":    "UK",
				"product_license_output": "html",
			},
		},
	})

	outA, err := bbcodeNode.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("bbcode node error: %v", err)
	}
	if outA == nil {
		t.Fatal("bbcode node returned nil")
	}
	fmt.Printf("after bbcode: bbcodeToHtml type %T//n", outA.GetMetadata()["bbcodeToHtml"])

	outB, err := genNode.Execute(context.Background(), outA)
	if err != nil {
		t.Fatalf("gen node error: %v", err)
	}
	if outB == nil {
		t.Fatal("gen node returned nil")
	}
	fmt.Printf("gen output payload: %v//n", outB.GetPayload())
}

const BBCODE_SRC = `//======================== START OF FUNCTION ==========================//
// FUNCTION: bbcodeToHtml                                            //
//=====================================================================//
function bbcodeToHtml(bbtext) {
	bbtags = {
		"[heading1]":  "<h1>",
		"[/heading1]": "</h1>",
		"[heading2]":  "<h2>",
		"[/heading2]": "</h2>",
		"[heading3]":  "<h3>",
		"[/heading3]": "</h3>",
		"[h1]":        "<h1>",
		"[/h1]":       "</h1>",
		"[h2]":        "<h2>",
		"[/h2]":       "</h2>",
		"[h3]":        "<h3>",
		"[/h3]":       "</h3>",

		"[paragraph]": "<p>",
		"[/paragraph]": "</p>",
		"[para]": "<p>",
		"[/para]": "</p>",
		"[p]": "<p>", 
		"[/p]": "</p>",
		"[left]": "<p style=\"text-align:left;\">",
		"[/left]": "</p>",
		"[right]": "<p style=\"text-align:right;\">", "[/right]": "</p>",
		"[center]": "<p style=\"text-align:center;\">", "[/center]": "</p>",
		"[justify]": ` + "`" + `<p style="text-align:justify;">` + "`" + `, "[/justify]": ` + "`" + `</p>` + "`" + `,

		"[bold]": ` + "`" + `<span style="font-weight:bold;">` + "`" + `, "[/bold]": ` + "`" + `</span>` + "`" + `,
		"[italic]": ` + "`" + `<span style="font-weight:bold;">` + "`" + `, "[/italic]": ` + "`" + `</span>` + "`" + `,
		"[underline]": ` + "`" + `<span style="text-decoration:underline;">` + "`" + `, "[/underline]": ` + "`" + `</span>` + "`" + `,
		"[b]": ` + "`" + `<span style="font-weight:bold;">` + "`" + `, "[/b]": ` + "`" + `</span>` + "`" + `,
		"[i]": ` + "`" + `<span style="font-weight:bold;">` + "`" + `, "[/i]": ` + "`" + `</span>` + "`" + `,
		"[u]": ` + "`" + `<span style="text-decoration:underline;">` + "`" + `, "[/u]": ` + "`" + `</span>` + "`" + `,
		"[break]":   ` + "`" + `<br>` + "`" + `,
		"[br]":      ` + "`" + `<br>` + "`" + `,
		"[newline]": ` + "`" + `<br>` + "`" + `,
		"[nl]":      ` + "`" + `<br>` + "`" + `,

		"[unordered_list]": ` + "`" + `<ul>` + "`" + `,
		"[/unordered_list]": ` + "`" + `</ul>` + "`" + `,
		"[list]": ` + "`" + `<ul>` + "`" + `,
		"[/list]": ` + "`" + `</ul>` + "`" + `,
		"[ul]": ` + "`" + `<ul>` + "`" + `,
		"[/ul]": ` + "`" + `</ul>` + "`" + `,

		"[ordered_list]": ` + "`" + `<ol>` + "`" + `,
		"[/ordered_list]": ` + "`" + `</ol>` + "`" + `,
		"[ol]": ` + "`" + `<ol>` + "`" + `,
		"[/ol]": ` + "`" + `</ol>` + "`" + `,
		"[list_item]": ` + "`" + `<li>` + "`" + `,
		"[/list_item]": ` + "`" + `</li>` + "`" + `,
		"[li]": ` + "`" + `<li>` + "`" + `,
		"[/li]": ` + "`" + `</li>` + "`" + `,

		"[*]": ` + "`" + `<li>` + "`" + `,
		"[/*]": ` + "`" + `</li>` + "`" + `,
		"[code]": ` + "`" + `<code>` + "`" + `,
		"[/code]": ` + "`" + `</code>` + "`" + `,
		"[preformatted]": ` + "`" + `<pre>` + "`" + `,
		"[/preformatted]": ` + "`" + `</pre>` + "`" + `,
		"[pre]": ` + "`" + `<pre>` + "`" + `,
		"[/pre]": ` + "`" + `</pre>` + "`" + `,
	}
	
	const keys = Object.keys(bbtags);
	
	keys.forEach((key)=>{
	    let value = bbtags[key];
	    bbtext = bbtext.split(key).join(value);
	});

// 	bbextended := map[string]string{
// 		` + "`" + `/\[url](.*?)\[\/url]/i` + "`" + `:                     ` + "`" + `<a href=\"http://$1\" title=\"$1\">$1</a>` + "`" + `,
// 		` + "`" + `/\[url=(.*?)\](.*?)\[\/url\]/i` + "`" + `:             ` + "`" + `<a href=\"$1\" title=\"$1\">$2</a>` + "`" + `,
// 		` + "`" + `/\[email=(.*?)\](.*?)\[\/email\]/i` + "`" + `:         ` + "`" + `<a href=\"mailto:$1\">$2</a>` + "`" + `,
// 		` + "`" + `/\[mail=(.*?)\](.*?)\[\/mail\]/i` + "`" + `:           ` + "`" + `<a href=\"mailto:$1\">$2</a>` + "`" + `,
// 		` + "`" + `/\[img\]([^[]*)\[\/img\]/i` + "`" + `:                 ` + "`" + `<img src=\"$1\" alt=\" \" />` + "`" + `,
// 		` + "`" + `/\[image\]([^[]*)\[\/image\]/i` + "`" + `:             ` + "`" + `<img src=\"$1\" alt=\" \" />` + "`" + `,
// 		` + "`" + `/\[image_left\]([^[]*)\[\/image_left\]/i` + "`" + `:   ` + "`" + `<img src=\"$1\" alt=\" \" class=\"img_left\" />` + "`" + `,
// 		` + "`" + `/\[image_right\]([^[]*)\[\/image_right\]/i` + "`" + `: ` + "`" + `<img src=\"$1\" alt=\" \" class=\"img_right\" />` + "`" + `,
// 	}

// 	for key, value := range bbextended {
// 		re := regexp.MustCompile(key)
// 		bbtext = string(re.ReplaceAll([]byte(bbtext), []byte(value)))
// 	}

	// foreach($bbextended as $match=>$replacement){
	// 	$bbtext = preg_replace($match, $replacement, $bbtext);
	// }
	return bbtext
}
msg.bbcodeToHtml = bbcodeToHtml;
return msg;`

const GEN_SRC = `const productTitle = msg.req.body.product_title ?? "";
const productVersion = msg.req.body.product_version ?? "";
const productAuthorName = msg.req.body.product_author_name ?? "";
const productCopyrightYear = msg.req.body.product_copyright_year ?? "";
const productLicenseOutput = msg.req.body.product_license_output ?? "";
const productCountryLaw = msg.req.body.product_country_law ?? "";

let error = "";

if (productLicenseOutput == "") {
    error = "License output is required field";
}

if (productCountryLaw == "") {
    error = "Country law is required field";
}

if (productCopyrightYear == "") {
    error = "Copyright year is required field";
}

if (productAuthorName == "") {
    error = "Author name is required field";
}


if (productVersion == "") {
    error = "Product version is required field";
}

if (productTitle == "") {
    error = "Product title is required field";
}

if (error != "") {
    msg.payload = {
        status: "error",
        message: error
    }
    return msg;
}

let license = msg.license_template;
license = license.split("{PRODUCT_TITLE}").join(productTitle)
license = license.split("{PRODUCT_VERSION}").join(productVersion)
license = license.split("{PRODUCT_COPYRIGHT}").join(productCopyrightYear)
license = license.split("{PRODUCT_AUTHOR}").join(productAuthorName)
license = license.split("{PRODUCT_COUNTRY}").join(productCountryLaw)

if (productLicenseOutput === "html") {
    license = msg.bbcodeToHtml(license);
}


if (productLicenseOutput === "text") {
    license = msg.bbcodeToHtml(license);
    license = license.replace(/<\/?[^>]+(>|$)/g, "");
}

msg.payload = {
    status: "success",
    data:{
        product_license: license,
    },
}
return msg;`
